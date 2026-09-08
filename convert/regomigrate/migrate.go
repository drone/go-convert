// Copyright 2022 Harness, Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package regomigrate migrates Harness policy-mgmt Rego pipeline policies
// so they keep working against a v0 pipeline payload while also working
// against a v1 payload (TargetDual), or so they work against v1 only
// (TargetV1Only) -- there is no version marker in the real runtime payload,
// so the policy itself has to be able to tell the shapes apart.
//
// It splits a policy into its top-level rule/function blocks. For each
// block that references a v0-only accessor idiom (stage.stage.type,
// step.step.type, .spec.execution.steps[_].step, etc.):
//   - TargetDual emits a second copy of the block with the idiom rewritten
//     to call the helper functions in helpers.go, right after the original.
//     Rego unions rule definitions that share the same head, so the v0
//     block and its v1 sibling simply OR together.
//   - TargetV1Only rewrites the block in place and drops the v0 form.
//
// Blocks that depend on step types go-convert has no v1 mapping for at all
// (BuildAndPushGCR, Chaos), or that can't be reliably told apart from other
// step types once collapsed into v1's run: shape (AquaTrivy, Bandit), are
// left untouched and flagged in the Report instead of guessed at.
package regomigrate

import (
	"fmt"
	"strings"
)

// Report summarizes what happened to a single migrated file.
type Report struct {
	Path        string
	Migrated    []string // blocks that were rewritten (dual: gained a v1 sibling; v1-only: rewritten in place)
	Unchanged   []string // blocks with no v0-shape dependency; left as-is, work under both
	Unsupported []string // blocks left v0-only with a reason they can't be auto-migrated
}

func (r *Report) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %d block(s) migrated, %d unchanged, %d unsupported\n", r.Path, len(r.Migrated), len(r.Unchanged), len(r.Unsupported))
	for _, u := range r.Unsupported {
		fmt.Fprintf(&b, "  UNSUPPORTED: %s\n", u)
	}
	return b.String()
}

// Target selects what shape(s) of pipeline payload a migrated file should
// end up understanding.
type Target int

const (
	// TargetDual keeps each original v0-shape block, adds a v1-shape sibling
	// after it, and appends helpers understanding both shapes. Use this when
	// v0 and v1 pipelines both still exist.
	TargetDual Target = iota
	// TargetV1Only rewrites each block's v0-shape idiom in place and appends
	// helpers understanding v1 only. Use this once an org is fully on v1.
	TargetV1Only
)

// MigrateSource migrates the given Rego source text for the given target
// and returns the migrated text plus a report of what happened.
// dualSiblingMarker prefixes the sibling block TargetDual inserts after an
// original v0-shape block. Re-running the migrator checks for it to avoid
// adding a second sibling after a block that already has one.
const dualSiblingMarker = "# regomigrate: v1 sibling of the block above"

func MigrateSource(path, src string, target Target) (string, *Report) {
	report := &Report{Path: path}
	blocks := splitBlocks(src)

	var out []string
	needsHelpers := false

	for i := 0; i < len(blocks); i++ {
		blk := blocks[i]
		trimmed := strings.TrimRight(blk, "\n")
		if strings.TrimSpace(trimmed) == "" {
			out = append(out, blk)
			continue
		}

		if !looksLikeRuleBlock(trimmed) {
			// Package/import declarations, comments-only blocks, constants.
			out = append(out, blk)
			continue
		}

		if reason := unsupportedReason(trimmed); reason != "" {
			suffix := "; left v0-only"
			if target == TargetV1Only {
				suffix = "; left as v0-only dead code -- it can never match a v1 payload"
			}
			report.Unsupported = append(report.Unsupported, fmt.Sprintf("%s -- %s%s", firstLine(trimmed), reason, suffix))
			out = append(out, blk)
			continue
		}

		v1Variant, changed := rewriteBlock(trimmed)
		if !changed {
			report.Unchanged = append(report.Unchanged, firstLine(trimmed))
			out = append(out, blk)
			continue
		}

		if target == TargetDual && blockHasSiblingAlready(blocks, i) {
			// Already migrated in a prior run: original block still has its
			// v0-only idiom (that's why rewriteBlock reports changed=true
			// above), but its v1 sibling is already sitting right after it.
			report.Unchanged = append(report.Unchanged, firstLine(trimmed))
			out = append(out, blk)
			continue
		}

		needsHelpers = true
		report.Migrated = append(report.Migrated, firstLine(trimmed))
		if target == TargetV1Only {
			out = append(out, v1Variant+"\n\n")
		} else {
			// Always separate the original block from its sibling with
			// exactly one blank line, regardless of how many (if any)
			// trailing newlines blk had -- otherwise a block with no
			// trailing blank line (e.g. the last block in a file with no
			// final newline) fuses with the sibling into a single block on
			// the next parse, and blockHasSiblingAlready can no longer see
			// the sibling as separate.
			out = append(out, strings.TrimRight(blk, "\n")+"\n\n"+dualSiblingMarker+"\n"+v1Variant+"\n")
		}
	}

	result := strings.Join(out, "")
	// Guard against re-running the migrator on its own output: once the
	// helper block for the target is already present, skip appending it
	// again (every block that calls it already reports "unchanged" above).
	if needsHelpers {
		if target == TargetV1Only {
			if !strings.Contains(src, v1OnlyHelpersMarker) {
				result = strings.TrimRight(result, "\n") + "\n" + v1OnlyHelpers
			}
		} else if !strings.Contains(src, dualHelpersMarker) {
			result = strings.TrimRight(result, "\n") + "\n" + dualHelpers
		}
	}
	return result, report
}

// blockHasSiblingAlready reports whether the next non-blank block after
// blocks[i] is a v1 sibling TargetDual already added for it in a prior run.
func blockHasSiblingAlready(blocks []string, i int) bool {
	for j := i + 1; j < len(blocks); j++ {
		if t := strings.TrimSpace(blocks[j]); t != "" {
			return strings.HasPrefix(t, dualSiblingMarker)
		}
	}
	return false
}

// looksLikeRuleBlock reports whether a block contains a Rego rule body
// (i.e. has a `{`), as opposed to being pure comments, an import, or a
// constant/value assignment with no body to rewrite.
func looksLikeRuleBlock(block string) bool {
	return strings.Contains(block, "{")
}

func firstLine(block string) string {
	for _, line := range strings.Split(block, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if len(t) > 80 {
			t = t[:80] + "..."
		}
		return t
	}
	return "(comment-only block)"
}

// splitBlocks splits Rego source into top-level chunks, tracking brace
// depth so a block boundary is only recognized at depth 0. Each returned
// chunk includes its own trailing blank-line separator so re-joining with
// strings.Join(chunks, "") reproduces the original file byte-for-byte when
// no rewrite happens.
func splitBlocks(src string) []string {
	lines := strings.SplitAfter(src, "\n")

	var blocks []string
	var cur strings.Builder
	depth := 0

	flush := func() {
		if cur.Len() > 0 {
			blocks = append(blocks, cur.String())
			cur.Reset()
		}
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)

		// A blank line at depth 0 ends the current block.
		if trimmed == "" && depth == 0 {
			cur.WriteString(line)
			flush()
			continue
		}

		cur.WriteString(line)
		depth += strings.Count(line, "{") - strings.Count(line, "}")
		if depth < 0 {
			depth = 0
		}
	}
	flush()

	return blocks
}

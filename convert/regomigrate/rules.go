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

package regomigrate

import (
	"fmt"
	"regexp"
	"strings"
)

// substitution rewrites one v0-only accessor idiom into a call against the
// helper functions in helpers.go. Order matters: more specific patterns run
// before the generic ones they'd otherwise be swallowed by.
type substitution struct {
	name string
	re   *regexp.Regexp
	repl string
}

var substitutions = []substitution{
	// input.pipeline.stages[i].stage.type etc: inline, unbound forms.
	{
		name: "stage-type-inline",
		re:   regexp.MustCompile(`input\.pipeline\.stages\[([^\]]+)\]\.stage\.type\b`),
		repl: `_stage_type(input.pipeline.stages[$1])`,
	},
	{
		name: "stage-name-inline",
		re:   regexp.MustCompile(`input\.pipeline\.stages\[([^\]]+)\]\.stage\.name\b`),
		repl: `_stage_name(input.pipeline.stages[$1])`,
	},
	{
		name: "stage-steps-type-inline",
		re:   regexp.MustCompile(`input\.pipeline\.stages\[([^\]]+)\]\.stage\.spec\.execution\.steps\[([^\]]+)\]\.step\.type\b`),
		repl: `_step_type(_stage_steps(input.pipeline.stages[$1])[$2])`,
	},
	{
		name: "stage-steps-inline",
		re:   regexp.MustCompile(`input\.pipeline\.stages\[([^\]]+)\]\.stage\.spec\.execution\.steps\[([^\]]+)\]\.step\b`),
		repl: `_stage_steps(input.pipeline.stages[$1])[$2]`,
	},
	// Anything else still wrapped in .stage inline: just drop the wrapper.
	{
		name: "stage-unwrap-inline",
		re:   regexp.MustCompile(`input\.pipeline\.stages\[([^\]]+)\]\.stage\b`),
		repl: `input.pipeline.stages[$1]`,
	},
	// stage := input.pipeline.stages[_] (no unwrap at bind time), then
	// stage.stage.type / stage.stage.spec... later in the body. Must run
	// before the single-.stage rules below, or the shorter pattern partially
	// matches inside the longer one.
	{
		name: "stage-stage-steps-type-var",
		re:   regexp.MustCompile(`\bstage\.stage\.spec\.execution\.steps\[([^\]]+)\]\.step\.type\b`),
		repl: `_step_type(_stage_steps(stage)[$1])`,
	},
	{
		name: "stage-stage-steps-var",
		re:   regexp.MustCompile(`\bstage\.stage\.spec\.execution\.steps\b`),
		repl: `_stage_steps(stage)`,
	},
	{
		name: "stage-stage-type-var",
		re:   regexp.MustCompile(`\bstage\.stage\.type\b`),
		repl: `_stage_type(stage)`,
	},
	{
		name: "stage-stage-name-var",
		re:   regexp.MustCompile(`\bstage\.stage\.name\b`),
		repl: `_stage_name(stage)`,
	},
	// stage := input.pipeline.stages[_].stage, then stage.type / stage.name
	// later in the body. Each pattern requires "stage"/"step" not be
	// preceded by "." -- otherwise it's not a bound variable at all, but the
	// tail of some other field-access chain (e.g. a template.rego's
	// input.template.spec.stages[i].stage.type, where "stage" is a literal
	// field reached via ".", not a bound var). Without that guard the regex
	// would still match the "stage.type" substring and splice a call onto
	// an unrelated, unbound "stage".
	{
		name: "stage-steps-type-var",
		re:   regexp.MustCompile(`(^|[^.\w])stage\.spec\.execution\.steps\[([^\]]+)\]\.step\.type\b`),
		repl: `${1}_step_type(_stage_steps(stage)[$2])`,
	},
	{
		name: "stage-steps-var",
		re:   regexp.MustCompile(`(^|[^.\w])stage\.spec\.execution\.steps\[([^\]]+)\]\.step\b`),
		repl: `${1}_stage_steps(stage)[$2]`,
	},
	{
		name: "stage-type-var",
		re:   regexp.MustCompile(`(^|[^.\w])stage\.type\b`),
		repl: `${1}_stage_type(stage)`,
	},
	{
		name: "stage-name-var",
		re:   regexp.MustCompile(`(^|[^.\w])stage\.name\b`),
		repl: `${1}_stage_name(stage)`,
	},
	{
		name: "step-type-var",
		re:   regexp.MustCompile(`(^|[^.\w])step\.type\b`),
		repl: `${1}_step_type(step)`,
	},
	{
		name: "step-identifier-var",
		re:   regexp.MustCompile(`(^|[^.\w])step\.identifier\b`),
		repl: `${1}_step_id(step)`,
	},
	{
		name: "step-script-var",
		re:   regexp.MustCompile(`(^|[^.\w])step\.spec\.source\.spec\.script\b`),
		repl: `${1}_step_script(step)`,
	},
}

// membershipCheckRe is shared between the env-single-membership-check
// substitution below and the occurrence-count guard in rewriteBlock. It
// doesn't need the preceding-character guard the bound-variable patterns
// above use: it's anchored on the literal "not contains(...," prefix with no
// wildcard gap, so an inline chain like `foo.stage.spec...` can never align
// with it.
var membershipCheckRe = regexp.MustCompile(`not\s+contains\(([^,]+),\s*stage\.spec\.infrastructure\.environment\.identifier\)`)

// envIdiomSubstitutions rewrite the environment-identifier idioms found in
// pipeline-environment and pipeline-multi-environments. They run before the
// generic substitutions above (and before each other, in this order).
//
// _stage_env_ids returns a set; indexing it with [_] to bind a fresh
// variable is a safe plain assignment, but Rego rejects new variables
// introduced under negation -- so the membership check below binds __env_id
// first, then negates a separate expression that only refers to bound vars.
var envIdiomSubstitutions = []substitution{
	{
		name: "env-multi-comprehension",
		re:   regexp.MustCompile(`\[s \| s = stage\.spec\.environments\.values\[[^\]]+\]\.identifier\]`),
		repl: `_stage_env_ids(stage)`,
	},
	{
		// Only safe when this idiom appears at most once per block (guarded
		// in rewriteBlock below) -- two occurrences would both bind the same
		// __env_id name via :=, which Rego rejects as redeclared.
		name: "env-single-membership-check",
		re:   membershipCheckRe,
		repl: "__env_id := _stage_env_ids(stage)[_]\n\tnot contains($1, __env_id)",
	},
	{
		// Anchored the same way as membershipCheckRe -- no extra guard needed.
		name: "env-single-missing-check",
		re:   regexp.MustCompile(`not\s+stage\.spec\.infrastructure\.environment\.identifier\b`),
		repl: `count(_stage_env_ids(stage)) == 0`,
	},
	{
		// A later reference to the raw v0 accessor in the same block
		// (typically inside an sprintf message) reuses the __env_id bound by
		// env-single-membership-check above. This one isn't keyword-anchored,
		// so it needs the same preceding-character guard as the
		// bound-variable patterns above.
		name: "env-single-remaining-reference",
		re:   regexp.MustCompile(`(^|[^.\w])stage\.spec\.infrastructure\.environment\.identifier\b`),
		repl: `${1}__env_id`,
	},
}

// unsupportedMarker flags a v0 idiom this tool refuses to migrate, with the
// reason why: either go-convert has no v1 mapping for the step type at all
// (BuildAndPushGCR, Chaos), or the step type can't be told apart from
// anything else once collapsed into v1's run: shape (AquaTrivy, Bandit).
// Rewriting these anyway would produce a rule that either never fires under
// v1, or fires on the wrong steps -- worse than leaving it v0-only.
type unsupportedMarker struct {
	re     *regexp.Regexp
	reason string
}

var unsupportedMarkers = []unsupportedMarker{
	{regexp.MustCompile(`\.spec\.host\b`), "references BuildAndPushGCR's .spec.host, which has no v1 mapping in go-convert"},
	{regexp.MustCompile(`\.spec\.experimentRef\b`), "references Chaos's .spec.experimentRef, which has no v1 mapping in go-convert"},
	{regexp.MustCompile(`expectedResilienceScore`), "references Chaos's expectedResilienceScore, which has no v1 mapping in go-convert"},
	{regexp.MustCompile(`\.enforce\.policySets\b`), "references .enforce.policySets, which security-test step types (AquaTrivy/Bandit) use and have no v1 mapping in go-convert"},
	{regexp.MustCompile(`"AquaTrivy"`), `references step type "AquaTrivy", which has no v1 mapping in go-convert`},
	{regexp.MustCompile(`"Bandit"`), `references step type "Bandit", which has no v1 mapping in go-convert`},
	{regexp.MustCompile(`\bfailureStrategies\[0\]`), "references Chaos-specific failureStrategies[0], which has no v1 mapping in go-convert"},
	{regexp.MustCompile(`"Chaos"`), `references step type "Chaos", which has no v1 mapping in go-convert`},
	{regexp.MustCompile(`\bexpected_chaos_step\b`), "references the Chaos-specific expected_chaos_step constant, which has no v1 mapping in go-convert"},
	{regexp.MustCompile(`\bsteps_contains_expected_chaos\b`), "references the Chaos-specific steps_contains_expected_chaos helper, which has no v1 mapping in go-convert"},
	{regexp.MustCompile(`\bstep_matches_expected\b`), "references the Chaos-specific step_matches_expected helper, which has no v1 mapping in go-convert"},
}

// knownStageSpecTails are the stage.spec.* accessor paths the substitutions
// above actually know how to migrate (execution steps, environment refs).
// Any other stage.spec.* accessor (SLO policy, IDP scorecard, Chaos
// experiment refs not already caught by unsupportedMarkers, etc.) has no
// known v1 mapping: leaving it untouched while the rest of the block gets
// rewritten would produce a v1 sibling that silently never matches (the
// field just doesn't exist on a v1 stage), reported as a clean migration.
// stageSpecReason below catches that before it happens.
var knownStageSpecTails = []string{
	"execution.steps",
	"infrastructure.environment.identifier",
	"environments.values",
}

var stageSpecInlineRe = regexp.MustCompile(`input\.pipeline\.stages\[[^\]]+\]\.stage\.spec\.([A-Za-z0-9_.]+)`)
var stageSpecVarRe = regexp.MustCompile(`(?:^|[^.\w])stage\.spec\.([A-Za-z0-9_.]+)`)

func isKnownStageSpecTail(tail string) bool {
	for _, known := range knownStageSpecTails {
		if tail == known || strings.HasPrefix(tail, known+".") {
			return true
		}
	}
	return false
}

// stageSpecReason returns why block references a stage.spec.* field with no
// known v1 mapping, or "" if every stage.spec.* access in it is one the
// substitutions handle.
func stageSpecReason(block string) string {
	for _, re := range []*regexp.Regexp{stageSpecInlineRe, stageSpecVarRe} {
		for _, match := range re.FindAllStringSubmatch(block, -1) {
			if tail := match[1]; !isKnownStageSpecTail(tail) {
				return fmt.Sprintf("references stage.spec.%s, which has no v1 mapping in go-convert", tail)
			}
		}
	}
	return ""
}

// unsupportedReason returns why block can't be auto-migrated, or "" if it
// doesn't match any known unsupported idiom.
func unsupportedReason(block string) string {
	for _, m := range unsupportedMarkers {
		if m.re.MatchString(block) {
			return m.reason
		}
	}
	return stageSpecReason(block)
}

// rewriteBlock applies all substitutions to block and reports whether any
// of them actually changed the text.
func rewriteBlock(block string) (rewritten string, changed bool) {
	rewritten = block
	// env-single-membership-check binds a fixed __env_id name via :=; a
	// second occurrence in the same block would redeclare it, which Rego
	// rejects. Skip that idiom (and its remaining-reference companion)
	// entirely for such blocks rather than emit invalid Rego.
	skipEnvID := len(membershipCheckRe.FindAllStringIndex(block, -1)) > 1
	for _, s := range envIdiomSubstitutions {
		if skipEnvID && (s.name == "env-single-membership-check" || s.name == "env-single-remaining-reference") {
			continue
		}
		next := s.re.ReplaceAllString(rewritten, s.repl)
		if next != rewritten {
			changed = true
			rewritten = next
		}
	}
	for _, s := range substitutions {
		next := s.re.ReplaceAllString(rewritten, s.repl)
		if next != rewritten {
			changed = true
			rewritten = next
		}
	}
	return rewritten, changed
}

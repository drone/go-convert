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

// This file defines the two versions of the helper-function block that
// migrate.go appends to a migrated policy: dualHelpers understands both v0
// and v1 pipeline payloads, v1OnlyHelpers understands v1 only. Both define
// the same function names (_stage_type, _step_type, etc.) so rules.go's
// substitutions work unchanged regardless of which one ends up in the file.
//
// The v0->v1 field mappings below come from go-convert's own v0tov1
// step/stage converters, cross-checked against a real OPA payload captured
// from the Harness platform. Known gaps:
//   - CI/Security/Custom stages have no v1 field left to detect them by, so
//     _stage_type only ever returns "Deployment" or the original v0 string.
//   - ShellScript, Plugin, Container and Bitrise steps all collapse into
//     v1's bare `run:` field with no discriminator, so _step_type's
//     ShellScript match (run present, no container) is a guess.
//   - BuildAndPushGCR, AquaTrivy, Bandit and Chaos steps have no v1 mapping
//     at all; rules that depend on them are left unmigrated instead of
//     guessed at (see unsupportedMarkers in rules.go).

// dualHelpersMarker flags dualHelpers' presence in an already-migrated file
// so migrate.go doesn't append a second copy on a re-run.
const dualHelpersMarker = "regomigrate: auto-generated helpers (v0+v1"

const dualHelpers = `
# --- regomigrate: auto-generated helpers (v0+v1 shapes) -- do not edit ----

_stage_type(s) = t {
	s.stage
	t := s.stage.type
}

_stage_type(s) = "Deployment" {
	not s.stage
	s.environment
}

_stage_type(s) = "Deployment" {
	not s.stage
	s.service
}

_stage_name(s) = n {
	s.stage
	n := s.stage.name
}

_stage_name(s) = s.name {
	not s.stage
}

_stage_steps(s) = steps {
	s.stage
	steps := [x | x := s.stage.spec.execution.steps[_].step]
}

_stage_steps(s) = s.steps {
	not s.stage
}

_step_type(st) = t {
	st.type
	t := st.type
}

_step_type(st) = "HarnessApproval" {
	not st.type
	st.approval.uses == "harness"
}

_step_type(st) = "K8sRollingDeploy" {
	not st.type
	st.template.uses == "k8sRollingDeployStep"
}

_step_type(st) = "K8sRollingDeploy" {
	not st.type
	st["template-metadata"].uses == "k8sRollingDeployStep"
}

_step_type(st) = "K8sRollingRollback" {
	not st.type
	st.template.uses == "k8sRollingRollbackStep"
}

_step_type(st) = "K8sRollingRollback" {
	not st.type
	st["template-metadata"].uses == "k8sRollingRollbackStep"
}

_step_type(st) = "HTTP" {
	not st.type
	st.run.container.image == "harnessdev/harness-http:harness-http-v0.0.1"
}

_step_type(st) = "ShellScript" {
	not st.type
	st.run
	not st.run.container
}

_step_id(st) = id {
	st.identifier
	id := st.identifier
}

_step_id(st) = st.id {
	not st.identifier
}

_step_script(st) = script {
	st.spec.source.spec.script
	script := st.spec.source.spec.script
}

_step_script(st) = st.run.script {
	not st.spec
}

# _stage_env_ids returns the set of environment identifiers a stage
# references (a v1 grouped-environment payload can carry more than one for
# the same stage). Each clause packs its match(es) into a set comprehension
# so every clause yields exactly one value (a set) for a given input --
# functions defined with = reject two different scalar outputs for the same
# input, but a single set value never hits that.
_stage_env_ids(s) = ids {
	s.stage
	ids := {id | id := s.stage.spec.infrastructure.environment.identifier} |
		{id | id := s.stage.spec.environments.values[_].identifier}
}

_stage_env_ids(s) = ids {
	not s.stage
	ids := {id | id := s.environment.id} |
		{id | id := s.environment.items[_].id}
}
# --- end regomigrate helpers ----------------------------------------------
`

// v1OnlyHelpersMarker is v1OnlyHelpers' equivalent of dualHelpersMarker.
const v1OnlyHelpersMarker = "regomigrate: auto-generated helpers (v1-only"

// v1OnlyHelpers is dualHelpers with every v0 clause dropped, for files
// migrated with --target=v1: their rule bodies were rewritten in place (no
// v0 form left behind) and will only ever see a v1 payload.
const v1OnlyHelpers = `
# --- regomigrate: auto-generated helpers (v1-only shape) -- do not edit ---
# Migrated with --target=v1: this file no longer understands v0 payloads.

_stage_type(s) = "Deployment" {
	s.environment
}

_stage_type(s) = "Deployment" {
	s.service
}

_stage_name(s) = s.name

_stage_steps(s) = s.steps

_step_type(st) = "HarnessApproval" {
	st.approval.uses == "harness"
}

_step_type(st) = "K8sRollingDeploy" {
	st.template.uses == "k8sRollingDeployStep"
}

_step_type(st) = "K8sRollingDeploy" {
	st["template-metadata"].uses == "k8sRollingDeployStep"
}

_step_type(st) = "K8sRollingRollback" {
	st.template.uses == "k8sRollingRollbackStep"
}

_step_type(st) = "K8sRollingRollback" {
	st["template-metadata"].uses == "k8sRollingRollbackStep"
}

_step_type(st) = "HTTP" {
	st.run.container.image == "harnessdev/harness-http:harness-http-v0.0.1"
}

_step_type(st) = "ShellScript" {
	st.run
	not st.run.container
}

_step_id(st) = st.id

_step_script(st) = st.run.script

_stage_env_ids(s) = ids {
	ids := {id | id := s.environment.id} |
		{id | id := s.environment.items[_].id}
}
# --- end regomigrate helpers ----------------------------------------------
`

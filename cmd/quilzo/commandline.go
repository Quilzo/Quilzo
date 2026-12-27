// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !front && !js

package main

// Every command there is, declared before anything runs.
//
// The part of Quilzo the public reaches on its own (front_js.go) is built
// without this file. It has no command line, and a program holds whatever its
// start-up mentions: left out of that, what only the owner uses is not in the
// program customers talk to, so it is smaller, starts sooner, and has less in
// it for somebody to find a way into.
func init() {
	agentCard = cardOfAgents
	contentAPI = withContentAPI

	declareAicmd()
	declareApprovalcmd()
	declareAttestcmd()
	declareCommandhelp()
	declareControlcmd()
	declareDecisioncmd()
	declareEvidencecmd()
	declareEvidencepush()
	declareExceptioncmd()
	declareMeetingcmd()
	declareMemberdatacmd()
	declareMetriccmd()
	declareOutpostcmd()
	declarePersoncmd()
	declarePopulationcmd()
	declarePosturecmd()
	declareProfilecmd()
	declareProgrammecmd()
	declareRegistercmd()
	declareRequirementcmd()
	declareRiskcmd()
	declareSoacmd()
	declareSolutioncmd()
	declareSourcecmd()
}

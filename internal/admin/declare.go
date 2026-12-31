// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !front

package admin

// What this package adds to a program when it starts. The part the public
// reaches on its own is built without it, so that none of it is there
// (cmd/quilzo/commandline.go).
func init() {
	declareAievidence()
	declareApprovalscreen()
	declareDecidingscreen()
	declareEvidencescreen()
	declareMeetings()
	declareMemberrecords()
	declareOneperson()
	declareProgrammescreen()
	declarePublicinstance()
	declareRegisterscreen()
	declareSecprofile()
	declareSourcesscreen()
}

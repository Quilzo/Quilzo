// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// goesWellIn are the commands no line of the table shows going well, because
// what they are about is not in that shop, and the test that shows it: of this
// package, or of the package named first.
var goesWellIn = map[string]string{
	"access review decide":      "TestARevokeAppliesAtOnceAndNeverLeavesNobodyInCharge",
	"agent answer":              "TestADecidersEscalationIsAnsweredAndTheRunGoesOn",
	"agent approve":             "TestAtTheConsoleAStepGoesAheadOnTheHashTypedBack",
	"agent decline":             "TestAnAgentEarnsAKindOfActionByItsRecord",
	"agent lessons adopt":       "TestALessonIsWrittenAndTriedFromTheCommandLine",
	"agent lessons reflect":     "TestALessonIsWrittenAndTriedFromTheCommandLine",
	"agent lessons retire":      "TestALessonIsWrittenAndTriedFromTheCommandLine",
	"agent lessons try":         "TestALessonIsWrittenAndTriedFromTheCommandLine",
	"agent program":             "TestAProgramThatChangedAfterReviewIsRefused",
	"agent resume":              "TestAHandOffTheReviewerRefusesWaitsForAPerson",
	"agent stop":                "TestStoppingABrowserRunEndsItWhereItIs",
	"agent template save":       "TestTheTemplateCommandsAreReachedFromTheCommandLine",
	"agent workspace":           "TestAnAgentWorksInItsWorkspace",
	"ai check":                  "TestAGatewayIsAnsweredFromTheDecision",
	"ai prove":                  "TestAskingWhatASystemElsewhereMayDo",
	"ai rules":                  "TestAGatewayIsAnsweredByTheRulesOnACall",
	"app push dismiss":          "TestANotificationIsSentFromTheCommandLine",
	"app push send":             "TestANotificationIsSentFromTheCommandLine",
	"approval reject":           "TestADecisionIsTurnedDownAndLookedAtAgainFromTheCommandLine",
	"approval review":           "TestADecisionIsTurnedDownAndLookedAtAgainFromTheCommandLine",
	"apps could":                "TestAConnectedAppIsEndedFromTheCommandLine",
	"apps disconnect":           "TestAConnectedAppIsEndedFromTheCommandLine",
	"apps receipt":              "TestAnAppsReceiptHoldsOnlyItsConnectionsCalls",
	"assistant embed":           "TestAChatbotFindsAPassageByWhatItMeans",
	"auditlog witness add":      "TestAStoresLogIsWitnessed",
	"auditlog witness remove":   "TestAWitnessIsTakenAwayFromTheCommandLine",
	"auditlog witness run":      "TestAStoresLogIsWitnessed",
	"auth cover":                "TestADeputyCoversForSomebodyAway",
	"auth elevate":              "TestRaisedAccessIsNeverOnesOwnToDecide",
	"auth recover":              "TestTheFirstAdministratorCanRecover",
	"board approve":             "TestWhatMembersLeaveIsLookedAfterFromTheCommandLine",
	"board delete":              "TestWhatMembersLeaveIsLookedAfterFromTheCommandLine",
	"booking paid":              "TestABookingWithADepositFromTheSiteToTheLetter",
	"booking returned":          "TestABookingWithADepositFromTheSiteToTheLetter",
	"cell warm":                 "TestACellIsWarmedWhereItsSettingsSay",
	"connect provider discover": "TestARemoteMCPServersSignInIsDiscovered",
	"connect revoke":            "TestAPersonConnectsTheirAccount",
	"connect start":             "TestAPersonConnectsTheirAccount",
	"demo":                      "TestTheDemonstrationComesBackOutWhole",
	"demo remove":               "TestTheDemonstrationComesBackOutWhole",
	"entity relies":             "TestAGroupOfCompaniesFromTheCommandLine",
	"entity report":             "TestAGroupOfCompaniesFromTheCommandLine",
	"eval import":               "TestAnImportedSetIsCheckedAndKeptByItsDigest",
	"eval jobs":                 "TestTheBuildingJobsCanBeDoneAndAreJudged",
	"eval seed":                 "TestASeedSetIsAddedOnceAndReadAsItWasWritten",
	"evidence confirm":          "TestAReadingIsConfirmedFromTheCommandLine",
	"evidence push":             "TestEvidencePushUsesTheJobsIdentityAndAKeyOfItsOwn",
	"evolve run":                "TestTheDemoPackingSearchSavesAParcel",
	"feature approve":           "TestAnInstallIsApprovedOverWhatItDoesNow",
	"feature decline":           "TestAnInstallIsTurnedDownFromTheCommandLine",
	"inbox reply":               "TestAVisitorAsksForAPersonAndIsAnsweredFromTheInbox",
	"integrations approve":      "TestAHeldCallIsApprovedOverTheWholeCall",
	"integrations call":         "TestWhatARemoteServerWroteCannotDriveTheTerminal",
	"integrations decline":      "TestAToolAPersonApprovesIsHeldUntilSomebodyElseDecides",
	"letters on":                "TestLettersGoFromTheCommandLine",
	"letters test":              "TestLettersGoFromTheCommandLine",
	"mail test":                 "TestLettersGoFromTheCommandLine",
	"media film":                "TestAMadeVideoIsStoredMarked",
	"media get":                 "internal/fetch TestEveryMethodReportsTheStatusThatCameBack",
	"member disable":            "TestWhatMembersLeaveIsLookedAfterFromTheCommandLine",
	"member enable":             "TestWhatMembersLeaveIsLookedAfterFromTheCommandLine",
	"member remove":             "TestRemovingAnAccountTakesWhereItSignedInFrom",
	"member roles":              "TestAPersonIsGivenARole",
	"member show":               "TestWhatMembersLeaveIsLookedAfterFromTheCommandLine",
	"memberdata decide":         "TestMembersRecordsAreReadOnlyWhereARuleNamesTheReader",
	"memberdata declare":        "TestARecordThatCannotBeReadIsNamedNotLeftOut",
	"memberdata erase":          "TestARecordThatCannotBeReadIsNamedNotLeftOut",
	"memberdata hide":           "TestWhatMembersLeaveIsLookedAfterFromTheCommandLine",
	"memberdata import":         "TestASpreadsheetIsLookedAtBeforeItIsBroughtIn",
	"memberdata let":            "TestWhatMembersLeaveIsLookedAfterFromTheCommandLine",
	"memberdata records":        "TestWhatMembersLeaveIsLookedAfterFromTheCommandLine",
	"memberdata remove":         "TestACollectionKeptForMembersIsNotTheContentStores",
	"memberdata show":           "TestMembersRecordsAreReadOnlyWhereARuleNamesTheReader",
	"memory confirm":            "TestAMemoryIsLetBeUsedFromTheCommandLine",
	"newsletter add":            "TestLettersGoFromTheCommandLine",
	"newsletter dismiss":        "TestLettersGoFromTheCommandLine",
	"newsletter send":           "TestLettersGoFromTheCommandLine",
	"newsletter test":           "TestLettersGoFromTheCommandLine",
	"oidc check":                "internal/oidc TestS256IsRequiredButAnAbsentListIsTolerated",
	"online fetch":              "TestTheCommandsOfAWebAppThatIsOnline",
	"online test":               "TestTheCommandsOfAWebAppThatIsOnline",
	"pay orders":                "TestABuyersDetailsCannotDriveTheTerminal",
	"pay sync":                  "TestAShopSellsAtExactlyThePublishedPrice",
	"pay voucher add":           "TestAVoucherCodeFromTheCommandLine",
	"pay voucher stop":          "TestAVoucherCodeFromTheCommandLine",
	"peer adopt":                "internal/replica TestAFullPullOverHTTP",
	"peer pull":                 "internal/replica TestAFullPullOverHTTP",
	"pending approve":           "TestAPendingChangeIsApprovedOverItsHash",
	"pending decline":           "TestAPendingChangeIsDeclinedWithoutAHash",
	"pending redeem":            "TestAnAdministratorsTokenWaitsAndGoesToWhoeverAsked",
	"pending show":              "TestAMappingThatMakesAdministratorsShowsTheLiveProvisioningTokens",
	"pending withdraw":          "TestAWayInAskedForWhileARequestWaitedDoesNotBlockTheNext",
	"person link":               "TestAnExportCarriesTheFilesInAPersonsRecords",
	"policy import":             "TestAnImportedPlanIsReadAgainstTheClosedList",
	"posture scan":              "TestPostureScanPrintsNoScore",
	"proof approval":            "TestAnApprovalIsProved",
	"proof script":              "TestAScriptsRecordIsProved",
	"proof stamp":               "TestABundleIsStampedByWhoeverHoldsIt",
	"public import":             "TestWhatIsMadePublicIsCarriedInAFolder",
	"register erase":            "TestAfterAnErasureNothingBesideTheStoreNamesThePerson",
	"research cite":             "TestAWorkIsCitedAndQuotedFromTheCommandLine",
	"research claim":            "TestAReportStatesOnlyNumbersItsCodeProduced",
	"research quote":            "TestAWorkIsCitedAndQuotedFromTheCommandLine",
	"research rerun":            "TestAReportStatesOnlyNumbersItsCodeProduced",
	"research run":              "TestAReportStatesOnlyNumbersItsCodeProduced",
	"research search":           "TestAWorkIsCitedAndQuotedFromTheCommandLine",
	"review approve":            "TestAReviewIsApprovedOverTheHashItShows",
	"reviews answer":            "TestWhatMembersLeaveIsLookedAfterFromTheCommandLine",
	"reviews hide":              "TestWhatMembersLeaveIsLookedAfterFromTheCommandLine",
	"reviews unhide":            "TestWhatMembersLeaveIsLookedAfterFromTheCommandLine",
	"self update":               "TestANewerDatabaseOfFlawsIsTakenIn",
	"shield repair":             "TestAWideTrustedNetworkAndAnUnreadableRecordAreFindings",
	"siem stream send":          "TestTheAuditStreamsRoundsAreSignedByTheWriter",
	"signals connect":           "TestConnectingAsksTheTransmitterForAStreamAndKeepsOnlyADigest",
	"site scripts approve":      "TestAScriptIsApprovedByOneOrTwoAdministrators",
	"site scripts evidence":     "TestTheEvidenceIsWhatCanRunWhereBuyButtonsAre",
	"site scripts fetch":        "TestAVendorsScriptIsFetchedIntoTheDraft",
	"site scripts revoke":       "TestAScriptIsApprovedByOneOrTwoAdministrators",
	"site scripts show":         "TestAVendorsScriptIsFetchedIntoTheDraft",
	"site scripts watch":        "TestTheWatchCommandSaysWhatDiffers",
	"source credential":         "TestASourcesCredentialIsTakenAway",
	"source run":                "TestSourcesOnTheCommandLine",
	"timestamp export":          "internal/timestamp TestRequestStoresAToken",
	"timestamp stamp":           "internal/timestamp TestRequestStoresAToken",
	"webhook test":              "internal/webhook TestRetriesReuseTheSameDeliveryID",
}

// neverTried are the commands no test shows going well, and why.
var neverTried = map[string]string{
	"browser install": "it fetches a browser from who makes it, and no test asks a real service",
	"desktop consent": "the desktop asks the person in front of it, and nobody is there in a test",
}

// Every command goes well somewhere. That each ends as its line says told
// nothing of a fifth of them: their only line was about a thing that is not
// there, so what they do when it is there was never looked at.
func TestEveryCommandGoesWellSomewhere(t *testing.T) {
	well := map[string]bool{}
	for _, r := range everyRow(t) {
		if r.exit != 0 && r.exit != goesOn {
			continue
		}
		words, _ := splitLine(t, r.line)
		for reSetBefore.MatchString(words[0]) {
			words = words[1:]
		}
		for i := range words {
			well[strings.Join(words[:i+1], " ")] = true
		}
	}
	known := map[string]bool{}
	for _, spelled := range commandsToTry(t) {
		c := spelled[0]
		known[c] = true
		test, why := goesWellIn[c], neverTried[c]
		switch {
		case well[c] && test+why != "":
			t.Errorf("%q has a line in %s that goes well, and is still among those that have none", c, theRows)
		case well[c]:
		case test != "" && why != "":
			t.Errorf("%q is said to be tried, and never to be", c)
		case test == "" && why == "":
			t.Errorf("nothing shows %q going well: give it such a line in %s, or name the test that does", c, theRows)
		}
	}
	tests := map[string]string{}
	for c, test := range goesWellIn {
		if !known[c] {
			t.Errorf("%q is no command any more", c)
		}
		dir, name, other := strings.Cut(test, " ")
		if other {
			dir = filepath.Join("..", "..", filepath.FromSlash(dir))
		} else {
			dir, name = ".", dir
		}
		if tests[dir] == "" {
			files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range files {
				b, err := os.ReadFile(f)
				if err != nil {
					t.Fatal(err)
				}
				tests[dir] += string(b)
			}
		}
		if !regexp.MustCompile(`(?m)^func ` + name + `\(t `).MatchString(tests[dir]) {
			t.Errorf("%q is said to go well in %s, and there is no such test", c, test)
		}
	}
	for c := range neverTried {
		if !known[c] {
			t.Errorf("%q is no command any more", c)
		}
	}
}

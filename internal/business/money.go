// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package business

import (
	"strings"

	"github.com/quilzo/quilzo/internal/spend"
)

// otherMoney are the countries whose money is not named after them, or that
// have more than one name for it in ISO 4217.
var otherMoney = map[string]string{
	"EUR": "AD AT AX BE BG BL CY DE EE ES FI FR GF GP GR HR IE IT LT LU LV MC ME MF MQ MT NL PM PT RE SI SK SM TF VA XK YT",
	"GBP": "GG IM JE", "CHF": "CH LI", "USD": "AS EC FM GU MH MP PR PW SV TC TL US VG VI", "DKK": "FO GL", "AUD": "KI NR TV",
	"NZD": "CK NU PN TK", "NOK": "SJ", "MXN": "MX", "CLP": "CL", "UYU": "UY", "COP": "CO", "BOB": "BO", "ILS": "IL PS",
	"XOF": "BF BJ CI GW ML NE SN TG", "XAF": "CF CG CM GA GQ TD", "XCD": "AG AI DM GD KN LC MS VC", "XPF": "NC PF WF",
}

// Money is the currency a country uses, GBP for GB, and "" when it is not
// known: what a price is in when nothing beside it says.
func Money(country string) string {
	country = strings.ToUpper(strings.TrimSpace(country))
	if len(country) != 2 || CountryName(country) == "" {
		return ""
	}
	for code, in := range otherMoney {
		if strings.Contains(" "+in+" ", " "+country+" ") {
			return code
		}
	}
	// ISO 4217 makes a currency's code from its country's two letters.
	found := ""
	for l := 'A'; l <= 'Z'; l++ {
		if c := country + string(l); spend.ValidCurrency(c) {
			if found != "" {
				return ""
			}
			found = c
		}
	}
	return found
}

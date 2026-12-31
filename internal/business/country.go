// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package business

import (
	"fmt"
	"slices"
	"strings"
)

// countries are the two letters of ISO 3166-1, and XK, which most of the
// world's post and maps use for Kosovo, each with its name in English.
const countries = "AF Afghanistan|AX Åland Islands|AL Albania|DZ Algeria|AS American Samoa|AD Andorra|AO Angola|AI Anguilla|" +
	"AG Antigua and Barbuda|AR Argentina|AM Armenia|AW Aruba|AU Australia|AT Austria|AZ Azerbaijan|BS Bahamas|" +
	"BH Bahrain|BD Bangladesh|BB Barbados|BY Belarus|BE Belgium|BZ Belize|BJ Benin|BM Bermuda|BT Bhutan|BO Bolivia|" +
	"BQ Bonaire, Sint Eustatius and Saba|BA Bosnia and Herzegovina|BW Botswana|BR Brazil|" +
	"IO British Indian Ocean Territory|VG British Virgin Islands|BN Brunei|BG Bulgaria|BF Burkina Faso|BI Burundi|" +
	"CV Cabo Verde|KH Cambodia|CM Cameroon|CA Canada|KY Cayman Islands|CF Central African Republic|TD Chad|CL Chile|" +
	"CN China|CX Christmas Island|CC Cocos (Keeling) Islands|CO Colombia|KM Comoros|CG Congo|" +
	"CD Congo, Democratic Republic|CK Cook Islands|CR Costa Rica|CI Côte d’Ivoire|HR Croatia|CU Cuba|CW Curaçao|" +
	"CY Cyprus|CZ Czechia|DK Denmark|DJ Djibouti|DM Dominica|DO Dominican Republic|EC Ecuador|EG Egypt|" +
	"SV El Salvador|GQ Equatorial Guinea|ER Eritrea|EE Estonia|SZ Eswatini|ET Ethiopia|FK Falkland Islands|" +
	"FO Faroe Islands|FJ Fiji|FI Finland|FR France|GF French Guiana|PF French Polynesia|GA Gabon|GM Gambia|" +
	"GE Georgia|DE Germany|GH Ghana|GI Gibraltar|GR Greece|GL Greenland|GD Grenada|GP Guadeloupe|GU Guam|" +
	"GT Guatemala|GG Guernsey|GN Guinea|GW Guinea-Bissau|GY Guyana|HT Haiti|HN Honduras|HK Hong Kong|HU Hungary|" +
	"IS Iceland|IN India|ID Indonesia|IR Iran|IQ Iraq|IE Ireland|IM Isle of Man|IL Israel|IT Italy|JM Jamaica|" +
	"JP Japan|JE Jersey|JO Jordan|KZ Kazakhstan|KE Kenya|KI Kiribati|XK Kosovo|KW Kuwait|KG Kyrgyzstan|LA Laos|" +
	"LV Latvia|LB Lebanon|LS Lesotho|LR Liberia|LY Libya|LI Liechtenstein|LT Lithuania|LU Luxembourg|MO Macao|" +
	"MG Madagascar|MW Malawi|MY Malaysia|MV Maldives|ML Mali|MT Malta|MH Marshall Islands|MQ Martinique|" +
	"MR Mauritania|MU Mauritius|YT Mayotte|MX Mexico|FM Micronesia|MD Moldova|MC Monaco|MN Mongolia|ME Montenegro|" +
	"MS Montserrat|MA Morocco|MZ Mozambique|MM Myanmar|NA Namibia|NR Nauru|NP Nepal|NL Netherlands|NC New Caledonia|" +
	"NZ New Zealand|NI Nicaragua|NE Niger|NG Nigeria|NU Niue|NF Norfolk Island|KP North Korea|MK North Macedonia|" +
	"MP Northern Mariana Islands|NO Norway|OM Oman|PK Pakistan|PW Palau|PS Palestine|PA Panama|PG Papua New Guinea|" +
	"PY Paraguay|PE Peru|PH Philippines|PN Pitcairn|PL Poland|PT Portugal|PR Puerto Rico|QA Qatar|RE Réunion|" +
	"RO Romania|RU Russia|RW Rwanda|BL Saint Barthélemy|SH Saint Helena, Ascension and Tristan da Cunha|" +
	"KN Saint Kitts and Nevis|LC Saint Lucia|MF Saint Martin|PM Saint Pierre and Miquelon|" +
	"VC Saint Vincent and the Grenadines|WS Samoa|SM San Marino|ST São Tomé and Príncipe|SA Saudi Arabia|SN Senegal|" +
	"RS Serbia|SC Seychelles|SL Sierra Leone|SG Singapore|SX Sint Maarten|SK Slovakia|SI Slovenia|" +
	"SB Solomon Islands|SO Somalia|ZA South Africa|KR South Korea|SS South Sudan|ES Spain|LK Sri Lanka|SD Sudan|" +
	"SR Suriname|SJ Svalbard and Jan Mayen|SE Sweden|CH Switzerland|SY Syria|TW Taiwan|TJ Tajikistan|TZ Tanzania|" +
	"TH Thailand|TL Timor-Leste|TG Togo|TK Tokelau|TO Tonga|TT Trinidad and Tobago|TN Tunisia|TR Türkiye|" +
	"TM Turkmenistan|TC Turks and Caicos Islands|TV Tuvalu|UG Uganda|UA Ukraine|AE United Arab Emirates|" +
	"GB United Kingdom|US United States|VI United States Virgin Islands|UY Uruguay|UZ Uzbekistan|VU Vanuatu|" +
	"VA Vatican City|VE Venezuela|VN Vietnam|WF Wallis and Futuna|EH Western Sahara|YE Yemen|ZM Zambia|ZW Zimbabwe"

// Country is one to choose.
type Country struct{ Code, Name string }

// Countries is all of them, by name.
func Countries() []Country {
	var out []Country
	for _, c := range strings.Split(countries, "|") {
		out = append(out, Country{c[:2], c[3:]})
	}
	return out
}

// CountryName is the name for two letters, "" when there is no such country.
func CountryName(code string) string {
	if len(code) != 2 {
		return ""
	}
	_, rest, ok := strings.Cut("|"+countries+"|", "|"+code+" ")
	if !ok {
		return ""
	}
	name, _, _ := strings.Cut(rest, "|")
	return name
}

// alsoCalled are countries by what else people write.
var alsoCalled = map[string]string{"uk": "GB", "great britain": "GB", "britain": "GB", "england": "GB", "scotland": "GB", "wales": "GB", "northern ireland": "GB",
	"usa": "US", "america": "US", "united states of america": "US", "holland": "NL", "czech republic": "CZ", "turkey": "TR", "uae": "AE",
	"republic of ireland": "IE", "eire": "IE", "ivory coast": "CI", "cape verde": "CV", "swaziland": "SZ", "burma": "MM", "macau": "MO"}

// ReadCountries is a list of countries as somebody writes it, by name or by
// two letters, as their letters and each once. A payment company takes only
// the letters, and UK is not among them.
func ReadCountries(said string) ([]string, error) {
	var out []string
	for _, one := range strings.FieldsFunc(said, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
		one = strings.Join(strings.Fields(one), " ")
		if one == "" {
			continue
		}
		name := strings.TrimPrefix(strings.ToLower(one), "the ")
		code := strings.ToUpper(name)
		if CountryName(code) == "" {
			code = alsoCalled[name]
		}
		for _, c := range Countries() {
			if code == "" && strings.EqualFold(c.Name, name) {
				code = c.Code
			}
		}
		if code == "" {
			return nil, fmt.Errorf("“%.60s” is no country known here. Write its name in English, such as Ireland, or its two letters, such as IE", one)
		}
		if !slices.Contains(out, code) {
			out = append(out, code)
		}
	}
	return out, nil
}

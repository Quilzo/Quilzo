// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package order

// Good is one thing somebody can order, as the shop sells it now. Whatever a
// shop keeps its products in, this is all that is asked of it here.
type Good struct {
	// ID is what an order names it by, and Name what people do.
	ID, Name string
	// Price is of one, in the smallest coin of Currency.
	Price    int64
	Currency string
	// Have is how many there are, and nil that it can always be made.
	Have *Free
}

// Shop is who sells, as the paper says it: only what is on the web app too.
type Shop struct {
	Name string
	// Address is where people come, and nothing where nobody does: somebody
	// who sells from home has not told where that is.
	Address, Phone, Email string
	// Number is the one it is registered under, and Wrong what happens with a
	// wrong or broken thing.
	Number, Wrong string
	// Years is how long who bought something is kept, and Keep that the country
	// asks for it.
	Years int
	Keep  string
	// Give is what the shop has to give with an order, where the country asks
	// for something and this program does not make it.
	Give string
}

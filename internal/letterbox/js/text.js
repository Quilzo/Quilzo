// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// The words of the pages that are published, for the search and the model. It
// owns the table text, which the computer fills.
//
// The other parts ask it for find(q, most), the passages that fit best, and
// site(), all of them.
export const part = () => ({ name: "text" });

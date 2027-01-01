// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Who may come in: people who join with a passkey, their sessions, the code for
// a new device, invitations, and who is blocked. It owns the table pass, and in
// code the kinds session, add, back, again, invite and door. In thing it owns
// the kind member.
//
// The other parts ask it who somebody is: who(cookie, now), which gives a
// member or null.
export const part = () => ({ name: "people" });

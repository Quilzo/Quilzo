// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// The bells: a device that wants to be rung, the rounds of ringing, and the
// owner's own telephone. It owns the table bell, and in code the kinds own and
// phone.
//
// The other parts have it ring: ring(topic, now).
export const part = () => ({ name: "bell" });

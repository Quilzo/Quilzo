// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package assist

import "context"

type samplingKey struct{}

// WithSampling marks a call as one of several asks of the same question
// whose agreement is measured (internal/decide). A route sent a
// temperature of 0 gives one answer however often it is asked, so the
// agreement between its answers measures nothing, and internal/gateway
// sends a call marked so to no such route.
func WithSampling(ctx context.Context) context.Context {
	return context.WithValue(ctx, samplingKey{}, true)
}

// Sampling says whether ctx is marked as WithSampling marks it.
func Sampling(ctx context.Context) bool {
	v, _ := ctx.Value(samplingKey{}).(bool)
	return v
}

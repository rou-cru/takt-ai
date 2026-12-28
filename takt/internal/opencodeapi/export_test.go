// Copyright (C) 2025 Takt AI Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package opencodeapi

// WithRunner replaces the process execution layer, so tests stub the CLI
// without shipping a fake binary. It is no part of the package's API.
func WithRunner(r runner) Option {
	return func(c *Client) { c.run = r }
}

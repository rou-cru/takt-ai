// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

package opencode

import (
	_ "embed"
	"sync"

	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
)

//go:embed plugin_ui.yaml
var pluginUIYAML []byte

var loadPluginUI = sync.OnceValues(func() (prompts.Registry, error) {
	return prompts.LoadUI(pluginUIYAML)
})

// DefaultPluginUI returns the validated embedded plugin UI registry, panicking
// if invalid because a build with broken UI templates must not run.
func DefaultPluginUI() prompts.Registry {
	reg, err := loadPluginUI()
	if err != nil {
		panic(texts.OpenCodePluginUILoadPrefix + err.Error())
	}
	return reg
}

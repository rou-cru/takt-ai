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

package model

// Private SQLite stores: the database/sql driver modernc.org/sqlite registers,
// and the URL scheme of a store's data source.
const (
	SQLiteDriver    = "sqlite"
	SQLiteDSNScheme = "file"
)

// Catalog agents of a maintenance cycle's lanes: the collector lane runs the
// simplify specialist, the verifier lane the verify specialist.
const (
	LaneAgentCollector = "simplify"
	LaneAgentVerifier  = "verify"
)

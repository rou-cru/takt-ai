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

package texts

// Archify installed-version and verification errors.
const (
	ArchifyReadPackageFmt        = "read archify %s: %w"
	ArchifyParsePackageFmt       = "parse archify %s: %w"
	ArchifyPackageNoVersionFmt   = "archify %s has no version"
	ArchifyNotFoundFmt           = "archify >= %s not found under %s"
	ArchifyDoctorFailedFmt       = "archify doctor failed: %w"
	ArchifyDoctorFailedOutputFmt = "archify doctor failed: %w: %s"
)

// Archify extracted-tree receipt and removal errors.
const (
	ArchifyInspectTreeFmt       = "inspect archify tree at %s: %w"
	ArchifyTreeNotReceiptFmt    = "archify tree at %s is not the one its recorded receipt lists"
	ArchifyTreeEntryUnlistable  = "archify tree entry is not a regular file or directory"
	ArchifyRecordReceiptFmt     = "record archify receipt: %w"
	ArchifyDirUnsatisfiedFmt    = "archify directory %s already exists and does not satisfy >= %s"
	ArchifyInspectDirFmt        = "inspect %s: %w"
	ArchifyInstallSkillFmt      = "install archify skill: %w"
	ArchifyPrepareSkillsDirFmt  = "prepare skills dir: %w"
	ArchifyCreateStagingDirFmt  = "create archify staging dir: %w"
	ArchifyPrepareStagedDirFmt  = "prepare staged archify dir: %w"
	ArchifyArchiveNoPayloadFmt  = "archify archive lacks valid >= %s payload"
	ArchifyArchiveUnsafePathFmt = "unsafe archify archive path %q"
	ArchifyArchiveSymlinkFmt    = "archify archive symlink refused: %q"
	ArchifyArchiveUnexpectedFmt = "unexpected archify archive entry %q"
	ArchifyArchiveUnsafeTgtFmt  = "unsafe archify archive target %q"
)

// Archify archive download and integrity errors.
const (
	ArchifyDownloadFmt        = "download archify archive: %w"
	ArchifyDownloadHTTPFmt    = "download archify archive %s: HTTP %d"
	ArchifyReadArchiveFmt     = "read archify archive: %w"
	ArchifyArchiveSizeFmt     = "archify archive has %d bytes, want %d"
	ArchifyArchiveChecksumFmt = "archify archive checksum mismatch: got %s, want %s"
	ArchifyOpenZipFmt         = "open archify zip: %w"
)

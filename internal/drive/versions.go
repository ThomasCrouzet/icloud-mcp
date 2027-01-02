package drive

import (
	"context"
	"time"
	"unicode/utf8"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
	"github.com/ThomasCrouzet/icloud-mcp/internal/machelper"
)

// Operation names of the file version tools.
const (
	OpListVersions   = "list_versions"
	OpReadVersion    = "read_version"
	OpRestoreVersion = "restore_version"
)

// Bounds of the file version tools. The helper uses the same values.
const (
	// MaxVersionRows bounds the rows of one version list.
	MaxVersionRows = 50
	// MaxVersionIDBytes bounds one version_id. A measured value has 316 to
	// 596 characters.
	MaxVersionIDBytes = 1024
)

// Deadlines of a restore, from the inside out. Each layer stays above the one
// inside it, so the inner layer reports the real outcome before an outer layer
// ends the call:
//
//	upload wait in the helper    120 s  RestoreUploadWait
//	helper work budget           135 s  RestoreHelperBudget
//	connector exchange           140 s  RestoreExchangeTimeout
//	tool deadline                150 s  cmd/icloud-mcp restoreToolTimeout
//
// helper/macos/Sources/HelperCore/Limits.swift holds the first two values and
// TestRestoreLimitsMatchTheHelper keeps both sides equal.
const (
	RestoreUploadWait      = 120 * time.Second
	RestoreHelperBudget    = 135 * time.Second
	RestoreExchangeTimeout = 140 * time.Second
)

// Reasons of the file version tools.
const (
	// ReasonVersionNotFound marks a version_id that resolves to no version.
	ReasonVersionNotFound = "version_not_found"
	// ReasonVersionNotForItem marks a version_id that belongs to another file.
	ReasonVersionNotForItem = "version_not_for_item"
	// ReasonVersionIsCurrent marks a restore of the current content, with
	// code validation. Nothing changes.
	ReasonVersionIsCurrent = "version_is_current"
	// ReasonVersionIsConflict marks a restore of a conflict version, with code
	// validation. ADR 0013 ships no conflict resolution, so the helper refuses
	// before any write. List and read still show the version.
	ReasonVersionIsConflict = "version_is_conflict"
	// ReasonVersionTypeDiffers marks a restore of a version with another file
	// name extension than the file, with code validation. The system call would
	// rename the file and could replace another file, so the helper refuses
	// before any write.
	ReasonVersionTypeDiffers = "version_type_differs"
)

// Version is one row of a version list. The saving computer is not part of
// the row: the probe found no value for it.
type Version struct {
	// VersionID is opaque. A caller passes it back and never parses it.
	VersionID string `json:"version_id"`
	Modified  string `json:"modified"`
	// Local is false when a read downloads the version first.
	Local bool `json:"local"`
	// Conflict is read only. No tool resolves a conflict.
	Conflict bool `json:"conflict"`
	// Current is true on the row of the current file.
	Current bool `json:"current"`
}

// VersionList is the bounded list of the versions that exist for one file.
type VersionList struct {
	Path      string    `json:"path"`
	Versions  []Version `json:"versions"`
	Truncated bool      `json:"truncated"`
}

// RestoreArgs selects one restore. Modified must equal the current modified
// value of the file.
type RestoreArgs struct {
	Path      string `json:"path"`
	VersionID string `json:"version_id"`
	Modified  string `json:"modified"`
}

// UploadUnconfirmed is the only upload state of a restore. macOS reports the
// upload of an item, never of one change, so no observed state proves that the
// restored text reached iCloud. Decision 0013 holds the measurements.
const UploadUnconfirmed = "unconfirmed"

// RestoreResult is the file after a restore. Bytes is the size of the restored
// content.
type RestoreResult struct {
	Item  Item `json:"item"`
	Bytes int  `json:"bytes"`
	// LocalRestored is true when the helper read the file back on this Mac and
	// found exactly the content of the version.
	LocalRestored bool `json:"local_restored"`
	// UploadState is always UploadUnconfirmed.
	UploadState string `json:"upload_state"`
}

type versionArgs struct {
	Path      string `json:"path"`
	VersionID string `json:"version_id"`
}

// ValidVersionID checks the shape of a version_id without decoding it: 1 to
// MaxVersionIDBytes characters of the standard base64 alphabet, with at most
// two padding characters at the end. The value stays opaque.
func ValidVersionID(id string) error {
	if id == "" {
		return validation("version_id is required")
	}
	if len(id) > MaxVersionIDBytes {
		return validation("version_id must be at most 1024 characters")
	}
	body := id
	for pad := 0; pad < 2 && len(body) > 0 && body[len(body)-1] == '='; pad++ {
		body = body[:len(body)-1]
	}
	if body == "" {
		return validation("version_id must come from list_drive_file_versions")
	}
	for i := 0; i < len(body); i++ {
		c := body[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '+', c == '/':
		default:
			return validation("version_id must come from list_drive_file_versions")
		}
	}
	return nil
}

// ListVersions returns the versions that exist for one file, the current file
// first. An empty list is not a fault: the helper lists the versions stored on
// this Mac, and iCloud can hold others.
func (c *Client) ListVersions(ctx context.Context, path string) (VersionList, error) {
	canonical, err := versionPath(path)
	if err != nil {
		return VersionList{}, err
	}
	var result VersionList
	if err := c.helper.Call(ctx, OpListVersions, pathArgs{Path: canonical}, false, &result); err != nil {
		return VersionList{}, err
	}
	if result.Path != canonical {
		return VersionList{}, protocol("the Drive helper returned another file")
	}
	if len(result.Versions) > MaxVersionRows {
		return VersionList{}, protocol("the Drive helper returned more versions than the bound")
	}
	if result.Versions == nil {
		result.Versions = []Version{}
	}
	for i, row := range result.Versions {
		if ValidVersionID(row.VersionID) != nil || !ValidTimestamp(row.Modified) {
			return VersionList{}, protocol("the Drive helper returned an invalid version row")
		}
		if row.Current && i != 0 {
			return VersionList{}, protocol("the Drive helper returned the current file out of order")
		}
	}
	return result, nil
}

// ReadVersion returns the bounded UTF-8 text of one version. The bound is
// MaxReadBytes and it is not an argument.
func (c *Client) ReadVersion(ctx context.Context, path, versionID string) (FileText, error) {
	canonical, err := versionPath(path)
	if err != nil {
		return FileText{}, err
	}
	if err := ValidVersionID(versionID); err != nil {
		return FileText{}, err
	}
	var text FileText
	args := versionArgs{Path: canonical, VersionID: versionID}
	if err := c.helper.Call(ctx, OpReadVersion, args, false, &text); err != nil {
		return FileText{}, err
	}
	switch {
	case text.Path != canonical:
		return FileText{}, protocol("the Drive helper returned another file")
	case text.Bytes != len(text.Content):
		return FileText{}, protocol("the Drive helper returned an inconsistent byte count")
	case text.Bytes > MaxReadBytes:
		return FileText{}, protocol("the Drive helper returned more text than the bound")
	case !utf8.ValidString(text.Content):
		return FileText{}, protocol("the Drive helper returned text that is not UTF-8")
	}
	return text, nil
}

// RestoreVersion replaces the current content of one file with one version.
// It sends one mutating request and never repeats it: an exchange that fails
// after the dispatch returns outcome_unknown. The call asks for the long
// exchange, because the helper waits for the upload.
func (c *Client) RestoreVersion(ctx context.Context, args RestoreArgs) (RestoreResult, error) {
	canonical, err := versionPath(args.Path)
	if err != nil {
		return RestoreResult{}, err
	}
	if err := ValidVersionID(args.VersionID); err != nil {
		return RestoreResult{}, err
	}
	if args.Modified == "" || !ValidTimestamp(args.Modified) {
		return RestoreResult{}, validation("modified must be the current modified value from get_drive_item")
	}
	wire := RestoreArgs{Path: canonical, VersionID: args.VersionID, Modified: args.Modified}
	var result RestoreResult
	long := machelper.WithExchangeTimeout(ctx, RestoreExchangeTimeout)
	if err := c.helper.Call(long, OpRestoreVersion, wire, true, &result); err != nil {
		return RestoreResult{}, err
	}
	if result.Item.Path != canonical || result.Bytes < 0 {
		return RestoreResult{}, outcomeUnknown("the Drive helper returned another item; read the file again before a retry")
	}
	if !result.LocalRestored {
		// A helper older than this field replaces the file and does not always
		// compare the text, so its success is no proof of a restore.
		return RestoreResult{}, outcomeUnknown("the Drive helper did not confirm the restored text; read the file again before a retry, and update the helper app to the version of the server")
	}
	// The client sets the value, so no helper reply can claim an upload.
	result.UploadState = UploadUnconfirmed
	return result, nil
}

func outcomeUnknown(message string) *helperclient.Error {
	return &helperclient.Error{Code: helperclient.CodeOutcomeUnknown, Reason: "unconfirmed", Message: message}
}

// versionPath applies the path rules of the Drive domain and refuses the root,
// which is not a file.
func versionPath(path string) (string, error) {
	canonical, err := CanonicalPath(path)
	if err != nil {
		return "", err
	}
	if canonical == "/" {
		return "", validation("path must name a file inside the iCloud Drive root")
	}
	return canonical, nil
}

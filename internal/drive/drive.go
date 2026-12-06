// Package drive talks to the iCloud Drive domain of the signed macOS helper.
// The helper owns the consent and the file system; this package owns the wire
// shape, the path rules, and the client. It never opens a network connection
// and never contacts iCloud directly.
package drive

import (
	"context"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
)

// Domain is the wire name of the Drive domain in the helper.
const Domain = "drive"

// ProtocolVersion is the helper protocol version that this package speaks.
const ProtocolVersion = helperclient.ProtocolVersion

// Operation names.
const (
	OpStatus        = "status"
	OpRequestAccess = "request_access"
	OpListItems     = "list_items"
	OpGet           = "get"
	OpReadFile      = "read_file"
	OpCreateFolder  = "create_folder"
	OpWriteFile     = "write_file"
	OpMoveItem      = "move_item"
	OpDelete        = "delete"
	OpDownloadItem  = "download_item"
	OpEvictItem     = "evict_item"
)

// Bounds of the Drive domain. They match the helper, so a caller cannot ask
// for more than the helper serves.
const (
	// MaxPathBytes bounds one path, absolute inside the root.
	MaxPathBytes = 1024
	// MaxPathComponents bounds the segments of one path.
	MaxPathComponents = 64
	// MaxNameBytes bounds one path segment.
	MaxNameBytes = 255
	// MaxListLimit bounds the rows of one listing.
	MaxListLimit = 200
	// DefaultListLimit is the row count of a listing without a limit.
	DefaultListLimit = 100
	// MaxReadBytes bounds the text that one read returns.
	MaxReadBytes = 256 << 10
	// DefaultReadBytes is the read bound without max_bytes.
	DefaultReadBytes = 64 << 10
	// ReadCeilingBytes bounds the file that one read opens.
	ReadCeilingBytes = 4 << 20
	// MaxWriteBytes bounds the text that one write stores.
	MaxWriteBytes = 256 << 10
	// DefaultMaxBytes is the connector response bound.
	DefaultMaxBytes = helperclient.MaxResponseBytes
)

// Status is the helper status of the Drive domain.
type Status = helperclient.Status

// Item is the metadata of one Drive item.
type Item struct {
	// Path is the canonical absolute path inside the root, for example
	// /Reports/q3.txt.
	Path          string  `json:"path"`
	Name          string  `json:"name"`
	Kind          string  `json:"kind"`
	Size          *int64  `json:"size"`
	Modified      *string `json:"modified"`
	DownloadState string  `json:"download_state"`
}

// ListArgs selects one listing.
type ListArgs struct {
	// Path is a canonical path inside the root. Empty means the root.
	Path string `json:"path"`
	// Limit bounds the rows. Zero selects DefaultListLimit.
	Limit int `json:"limit"`
	// After resumes a listing at the next name.
	After string `json:"after,omitempty"`
}

// ListResult is one page of a listing.
type ListResult struct {
	Path      string `json:"path"`
	Items     []Item `json:"items"`
	Truncated bool   `json:"truncated"`
	NextAfter string `json:"next_after,omitempty"`
}

// FileText is the bounded text of one file.
type FileText struct {
	Path          string `json:"path"`
	Content       string `json:"content"`
	Size          int64  `json:"size"`
	Bytes         int    `json:"bytes"`
	Truncated     bool   `json:"truncated"`
	DownloadState string `json:"download_state"`
}

// WriteArgs stores text in one file. IfModified must equal the current
// modification token of an existing file.
type WriteArgs struct {
	Path       string `json:"path"`
	Content    string `json:"content"`
	IfModified string `json:"if_modified,omitempty"`
}

// MoveArgs renames or moves one item inside the root.
type MoveArgs struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// DeleteArgs moves one item to the Trash. ConfirmName must repeat the item
// name exactly. Recursive must be true to delete a folder that holds entries.
type DeleteArgs struct {
	Path        string `json:"path"`
	ConfirmName string `json:"confirm_name"`
	Recursive   bool   `json:"recursive"`
}

// DeleteResult confirms one delete.
type DeleteResult struct {
	Deleted bool   `json:"deleted"`
	Path    string `json:"path"`
}

// ItemResult wraps one item, which is the helper shape of a single-item
// operation.
type ItemResult struct {
	Item Item `json:"item"`
}

// Client is the Drive client of the helper. It is safe for concurrent use.
type Client struct {
	helper *helperclient.Client
}

// NewClient returns a Drive client with an injected launcher and verifier.
func NewClient(options helperclient.Options) *Client {
	options.Domain = Domain
	return &Client{helper: helperclient.NewClient(options)}
}

// NewDefaultClient returns the production Drive client of this platform. On a
// platform other than macOS every call fails with reason not_darwin.
func NewDefaultClient() *Client {
	return &Client{helper: helperclient.NewDefaultClient(Domain)}
}

// NewAuthorizeClient returns a production client that starts its helper with
// --request-access. Use it only for the authorize command.
func NewAuthorizeClient() *Client {
	return &Client{helper: helperclient.NewAuthorizeClient(Domain)}
}

// Close releases the socket and token files of this client's helper.
func (c *Client) Close() {
	if c != nil && c.helper != nil {
		c.helper.Close()
	}
}

// Status returns the helper status. It never needs the Drive consent.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var status Status
	err := c.helper.Call(ctx, OpStatus, nil, false, &status)
	return status, err
}

// RequestAccess reports that macOS grants iCloud Drive access in System
// Settings, not by a prompt. The helper answers authorization/not_allowed.
func (c *Client) RequestAccess(ctx context.Context) (Status, error) {
	var status Status
	err := c.helper.Call(ctx, OpRequestAccess, nil, false, &status)
	return status, err
}

// ListItems returns one page of a listing.
func (c *Client) ListItems(ctx context.Context, args ListArgs) (ListResult, error) {
	limit := args.Limit
	if limit == 0 {
		limit = DefaultListLimit
	}
	if limit < 1 || limit > MaxListLimit {
		return ListResult{}, validation("limit must be between 1 and 200")
	}
	path, err := CanonicalPath(args.Path)
	if err != nil {
		return ListResult{}, err
	}
	wire := ListArgs{Path: path, Limit: limit, After: args.After}
	var result ListResult
	if err := c.helper.Call(ctx, OpListItems, wire, false, &result); err != nil {
		return ListResult{}, err
	}
	if len(result.Items) > limit {
		return ListResult{}, protocol("the Drive helper returned more items than the limit")
	}
	if result.Items == nil {
		result.Items = []Item{}
	}
	for _, item := range result.Items {
		if !itemInside(item.Path, path) {
			return ListResult{}, protocol("the Drive helper returned an item outside the listed folder")
		}
		if !ValidKind(item.Kind) {
			return ListResult{}, protocol("the Drive helper returned an unknown item kind")
		}
	}
	return result, nil
}

// Get returns the metadata of one item.
func (c *Client) Get(ctx context.Context, path string) (Item, error) {
	canonical, err := CanonicalPath(path)
	if err != nil {
		return Item{}, err
	}
	var result ItemResult
	if err := c.helper.Call(ctx, OpGet, pathArgs{Path: canonical}, false, &result); err != nil {
		return Item{}, err
	}
	if result.Item.Path != canonical {
		return Item{}, protocol("the Drive helper returned another item")
	}
	return result.Item, nil
}

// ReadFile returns the bounded text of one file.
func (c *Client) ReadFile(ctx context.Context, path string, maxBytes int) (FileText, error) {
	canonical, err := CanonicalPath(path)
	if err != nil {
		return FileText{}, err
	}
	if maxBytes == 0 {
		maxBytes = DefaultReadBytes
	}
	if maxBytes < 1 || maxBytes > MaxReadBytes {
		return FileText{}, validation("max_bytes must be between 1 and 262144")
	}
	var text FileText
	args := readArgs{Path: canonical, MaxBytes: maxBytes}
	if err := c.helper.Call(ctx, OpReadFile, args, false, &text); err != nil {
		return FileText{}, err
	}
	if text.Path != canonical {
		return FileText{}, protocol("the Drive helper returned another file")
	}
	if text.Bytes != len(text.Content) {
		return FileText{}, protocol("the Drive helper returned an inconsistent byte count")
	}
	return text, nil
}

// CreateFolder creates one folder inside the root.
func (c *Client) CreateFolder(ctx context.Context, path string) (Item, error) {
	canonical, err := CanonicalPath(path)
	if err != nil {
		return Item{}, err
	}
	if canonical == "/" {
		return Item{}, validation("path must name a folder inside the iCloud Drive root")
	}
	var result ItemResult
	if err := c.helper.Call(ctx, OpCreateFolder, pathArgs{Path: canonical}, true, &result); err != nil {
		return Item{}, err
	}
	if result.Item.Path != canonical {
		return Item{}, protocol("the Drive helper returned another item")
	}
	return result.Item, nil
}

// WriteFile creates or replaces one text file.
func (c *Client) WriteFile(ctx context.Context, args WriteArgs) (Item, error) {
	canonical, err := CanonicalPath(args.Path)
	if err != nil {
		return Item{}, err
	}
	if canonical == "/" {
		return Item{}, validation("path must name a file inside the iCloud Drive root")
	}
	if !utf8.ValidString(args.Content) {
		return Item{}, validation("content must be valid UTF-8")
	}
	if len(args.Content) > MaxWriteBytes {
		return Item{}, validation("content must be at most 262144 bytes")
	}
	if args.IfModified != "" && !helperclient.ValidTimestamp(args.IfModified) {
		return Item{}, validation("if_modified must be a modified value from get_drive_item")
	}
	wire := WriteArgs{Path: canonical, Content: args.Content, IfModified: args.IfModified}
	var result ItemResult
	if err := c.helper.Call(ctx, OpWriteFile, wire, true, &result); err != nil {
		return Item{}, err
	}
	if result.Item.Path != canonical {
		return Item{}, protocol("the Drive helper returned another item")
	}
	return result.Item, nil
}

// Move renames or moves one item inside the root.
func (c *Client) Move(ctx context.Context, args MoveArgs) (Item, error) {
	from, err := CanonicalPath(args.From)
	if err != nil {
		return Item{}, err
	}
	to, err := CanonicalPath(args.To)
	if err != nil {
		return Item{}, err
	}
	if from == "/" || to == "/" {
		return Item{}, validation("from and to must name items inside the iCloud Drive root")
	}
	if from == to {
		return Item{}, validation("from and to must differ")
	}
	var result ItemResult
	if err := c.helper.Call(ctx, OpMoveItem, MoveArgs{From: from, To: to}, true, &result); err != nil {
		return Item{}, err
	}
	if result.Item.Path != to {
		return Item{}, protocol("the Drive helper returned another item")
	}
	return result.Item, nil
}

// Delete moves one item to the Trash. The name must match exactly, so a
// caller cannot delete a different item than the one it named. A folder that
// holds entries needs Recursive: the whole subtree then goes to the Trash.
func (c *Client) Delete(ctx context.Context, args DeleteArgs) (DeleteResult, error) {
	canonical, err := CanonicalPath(args.Path)
	if err != nil {
		return DeleteResult{}, err
	}
	if canonical == "/" {
		return DeleteResult{}, validation("path must name an item inside the iCloud Drive root")
	}
	if args.ConfirmName != nameOf(canonical) {
		return DeleteResult{}, validation("confirm_name must repeat the name of the item exactly")
	}
	var result DeleteResult
	wire := DeleteArgs{Path: canonical, ConfirmName: args.ConfirmName, Recursive: args.Recursive}
	if err := c.helper.Call(ctx, OpDelete, wire, true, &result); err != nil {
		return DeleteResult{}, err
	}
	if !result.Deleted || result.Path != canonical {
		return DeleteResult{}, protocol("the Drive helper returned an unexpected delete result")
	}
	return result, nil
}

// Download asks macOS to make one item local. It does not wait for the
// download to finish.
func (c *Client) Download(ctx context.Context, path string) (Item, error) {
	return c.oneItem(ctx, OpDownloadItem, path)
}

// Evict removes the local copy of one item. The item stays in iCloud.
func (c *Client) Evict(ctx context.Context, path string) (Item, error) {
	return c.oneItem(ctx, OpEvictItem, path)
}

func (c *Client) oneItem(ctx context.Context, op, path string) (Item, error) {
	canonical, err := CanonicalPath(path)
	if err != nil {
		return Item{}, err
	}
	if canonical == "/" {
		return Item{}, validation("path must name an item inside the iCloud Drive root")
	}
	var result ItemResult
	if err := c.helper.Call(ctx, op, pathArgs{Path: canonical}, op == OpEvictItem, &result); err != nil {
		return Item{}, err
	}
	if result.Item.Path != canonical {
		return Item{}, protocol("the Drive helper returned another item")
	}
	return result.Item, nil
}

type pathArgs struct {
	Path string `json:"path"`
}

type readArgs struct {
	Path     string `json:"path"`
	MaxBytes int    `json:"max_bytes"`
}

// CanonicalPath returns the absolute-inside-root form of one caller path. It
// refuses a path that leaves the root, a control character, and a value above
// the bounds. Each component is Unicode NFC, so a decomposed and a
// precomposed name are one path.
func CanonicalPath(text string) (string, error) {
	if len(text) > MaxPathBytes {
		return "", validation("path must be at most 1024 bytes")
	}
	if !utf8.ValidString(text) {
		return "", validation("path must be valid UTF-8")
	}
	var components []string
	for _, raw := range strings.Split(text, "/") {
		if raw == "" {
			continue
		}
		if raw == "." || raw == ".." {
			return "", validation("path must not contain . or .. segments")
		}
		for _, r := range raw {
			if r < 0x20 || r == 0x7f {
				return "", validation("path must not contain a control character")
			}
		}
		component := norm.NFC.String(raw)
		if len(component) > MaxNameBytes {
			return "", validation("a path component must be at most 255 bytes")
		}
		components = append(components, component)
	}
	if len(components) > MaxPathComponents {
		return "", validation("path must have at most 64 components")
	}
	if len(components) == 0 {
		return "/", nil
	}
	return "/" + strings.Join(components, "/"), nil
}

// ValidKind reports the item kinds of the protocol.
func ValidKind(kind string) bool {
	switch kind {
	case "file", "folder", "symlink", "other":
		return true
	default:
		return false
	}
}

// ValidDownloadState reports the download states of the protocol.
func ValidDownloadState(state string) bool {
	switch state {
	case "current", "downloaded", "not_downloaded", "downloading", "not_ubiquitous":
		return true
	default:
		return false
	}
}

func nameOf(path string) string {
	if index := strings.LastIndexByte(path, '/'); index >= 0 {
		return path[index+1:]
	}
	return path
}

// itemInside reports whether path equals parent or sits inside it.
func itemInside(path, parent string) bool {
	if parent == "/" {
		return strings.HasPrefix(path, "/")
	}
	return path == parent || strings.HasPrefix(path, parent+"/")
}

func validation(message string) *helperclient.Error {
	return &helperclient.Error{Code: helperclient.CodeValidation, Message: message}
}

func protocol(message string) *helperclient.Error {
	return helperclient.ProtocolError(helperclient.ReasonBadResponse, message)
}

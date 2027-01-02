// Package photos talks to the Photos domain of the signed macOS helper. The
// helper owns the Photos consent and PhotoKit; this package owns the wire
// shape, the bounds, and the client. It never opens a network connection and
// never reads a photo file directly.
package photos

import (
	"context"
	"encoding/base64"
	"slices"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
)

// Domain is the wire name of the Photos domain in the helper.
const Domain = "photos"

// ProtocolVersion is the helper protocol version that this package speaks.
const ProtocolVersion = helperclient.ProtocolVersion

// Operation names.
const (
	OpStatus          = "status"
	OpRequestAccess   = "request_access"
	OpListAlbums      = "list_albums"
	OpSearchAssets    = "search_assets"
	OpGetAsset        = "get_asset"
	OpExportAsset     = "export_asset"
	OpUpdateAsset     = "update_asset"
	OpCreateAlbum     = "create_album"
	OpAddToAlbum      = "add_to_album"
	OpRemoveFromAlbum = "remove_from_album"
	OpImportAsset     = "import_asset"
)

// Bounds of the Photos domain. They match the helper, so a caller cannot ask
// for more than the helper serves.
const (
	// MaxAlbums bounds the albums of one listing.
	MaxAlbums = 500
	// DefaultSearchLimit is the asset count of a search without a limit.
	DefaultSearchLimit = 50
	// MaxSearchLimit bounds the assets of one search.
	MaxSearchLimit = 200
	// MaxIdentifierBytes bounds one album or asset identifier.
	MaxIdentifierBytes = 1024
	// MaxTitleBytes bounds one album title.
	MaxTitleBytes = 255
	// DefaultMaxPixels is the longest side of an exported JPEG without a
	// request value.
	DefaultMaxPixels = 512
	// MinMaxPixels is the smallest accepted longest side.
	MinMaxPixels = 64
	// MaxMaxPixels is the largest accepted longest side.
	MaxMaxPixels = 1024
	// MaxImageBytes bounds one encoded JPEG. The base64 form stays below the
	// 256 KiB result budget of the MCP layer.
	MaxImageBytes = 128 << 10
	// MaxOffset bounds the search cursor.
	MaxOffset = 1_000_000
)

// Authorization values reported by status.
const (
	AuthorizationFullAccess    = "full_access"
	AuthorizationLimited       = "limited"
	AuthorizationNotDetermined = "not_determined"
	AuthorizationDenied        = "denied"
	AuthorizationRestricted    = "restricted"
)

// Status is the helper status of the Photos domain.
type Status = helperclient.Status

// Album kinds that list_albums reports and accepts as a filter.
const (
	KindAlbum       = "album"
	KindSmartAlbum  = "smart_album"
	KindSharedAlbum = "shared_album"
)

// AlbumKinds lists every album kind, in listing order.
var AlbumKinds = []string{KindAlbum, KindSmartAlbum, KindSharedAlbum}

// ValidAlbumKind reports whether kind names one album kind.
func ValidAlbumKind(kind string) bool { return slices.Contains(AlbumKinds, kind) }

// Album is one album of the library. A shared album has the kind
// shared_album. PhotoKit names no owner, subscriber, or role, so the type has
// no field for one.
//
// The output schema types Kind as a string and names the known values in its
// description. It has no enum, so a kind from a newer helper passes through
// and never breaks a reply. Only the input filter of list_photo_albums has the
// enum. A test keeps the description equal to AlbumKinds.
type Album struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Kind  string `json:"kind" jsonschema_description:"Known kinds: album, smart_album, shared_album. A newer helper can report another."`
	Count *int64 `json:"count"`
}

// Location is the place of one asset. It is present only when the caller asks
// for it, because it is sensitive.
type Location struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

// Asset is the metadata of one photo or video.
type Asset struct {
	ID              string    `json:"id"`
	MediaType       string    `json:"media_type"`
	Favorite        bool      `json:"favorite"`
	Hidden          bool      `json:"hidden"`
	Width           int       `json:"width"`
	Height          int       `json:"height"`
	CreatedAt       *string   `json:"created_at"`
	ModifiedAt      *string   `json:"modified_at"`
	DurationSeconds *float64  `json:"duration_seconds,omitempty"`
	Location        *Location `json:"location,omitempty"`
}

// SearchArgs selects one search over the library.
type SearchArgs struct {
	From            time.Time
	To              time.Time
	AlbumID         string
	MediaType       string
	Favorite        *bool
	Limit           int
	Offset          int
	IncludeLocation bool
}

// SearchResult is one page of a search.
type SearchResult struct {
	Assets     []Asset `json:"assets"`
	Truncated  bool    `json:"truncated"`
	NextOffset *int    `json:"next_offset,omitempty"`
}

// AlbumsResult is one page of an album listing.
type AlbumsResult struct {
	Albums    []Album `json:"albums"`
	Truncated bool    `json:"truncated"`
}

// Export is one downscaled JPEG of an asset, base64 encoded.
type Export struct {
	Asset       Asset  `json:"asset"`
	MIMEType    string `json:"mime_type"`
	Bytes       int    `json:"bytes"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	Downscaled  bool   `json:"downscaled"`
	ImageBase64 string `json:"image_base64"`
}

// JPEG returns the decoded image bytes.
func (e Export) JPEG() ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(e.ImageBase64)
	if err != nil {
		return nil, protocol("the Photos helper returned an invalid image")
	}
	if len(raw) != e.Bytes {
		return nil, protocol("the Photos helper returned an inconsistent image size")
	}
	return raw, nil
}

// AlbumResult wraps one album, which is the helper shape of an album
// operation.
type AlbumResult struct {
	Album Album `json:"album"`
}

// AssetResult wraps one asset.
type AssetResult struct {
	Asset Asset `json:"asset"`
}

// UpdateArgs changes the flags of one asset.
type UpdateArgs struct {
	ID       string
	Favorite *bool
	Hidden   *bool
}

// Client is the Photos client of the helper. It is safe for concurrent use.
type Client struct {
	helper *helperclient.Client
	// staging holds the files of the next imports.
	staging stagingStore
}

// NewClient returns a Photos client with an injected launcher and verifier.
func NewClient(options helperclient.Options) *Client {
	options.Domain = Domain
	return &Client{helper: helperclient.NewClient(options)}
}

// NewDefaultClient returns the production Photos client of this platform. On
// a platform other than macOS every call fails with reason not_darwin.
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

// Status returns the helper status. It never needs the Photos grant.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var status Status
	err := c.helper.Call(ctx, OpStatus, nil, false, &status)
	return status, err
}

// RequestAccess asks macOS for the Photos grant. The helper allows it only
// when it was started with --request-access.
func (c *Client) RequestAccess(ctx context.Context) (Status, error) {
	var status Status
	err := c.helper.Call(ctx, OpRequestAccess, nil, false, &status)
	return status, err
}

// ListAlbums returns the albums of the library. An empty kind lists every
// kind. A kind filter needs a helper that knows the field: an older helper
// refuses it, and the client reports a helper version problem.
func (c *Client) ListAlbums(ctx context.Context, limit int, kind string) (AlbumsResult, error) {
	if limit == 0 {
		limit = MaxAlbums
	}
	if limit < 1 || limit > MaxAlbums {
		return AlbumsResult{}, validation("limit must be between 1 and 500")
	}
	if kind != "" && !ValidAlbumKind(kind) {
		return AlbumsResult{}, validation("kind must be album, smart_album, or shared_album")
	}
	var result AlbumsResult
	if err := c.helper.Call(ctx, OpListAlbums, listAlbumsArgs{Limit: limit, Kind: kind}, false, &result); err != nil {
		if typed := AsError(err); kind != "" && typed != nil && typed.FromHelper &&
			typed.Code == CodeValidation && typed.Reason == reasonUnknownField {
			// A retry cannot succeed until the helper app is updated.
			outdated := helperclient.Unavailable(ReasonFilterUnsupported,
				"the installed macOS helper does not support the kind filter; install the current IcloudMcpHelper.app or list without a kind")
			outdated.Retryable = false
			return AlbumsResult{}, outdated
		}
		return AlbumsResult{}, err
	}
	if len(result.Albums) > limit {
		return AlbumsResult{}, protocol("the Photos helper returned more albums than the limit")
	}
	for _, album := range result.Albums {
		if kind != "" && album.Kind != kind {
			return AlbumsResult{}, protocol("the Photos helper returned an album of another kind than the filter")
		}
	}
	if result.Albums == nil {
		result.Albums = []Album{}
	}
	return result, nil
}

// Search returns the assets that match args.
func (c *Client) Search(ctx context.Context, args SearchArgs) (SearchResult, error) {
	limit := args.Limit
	if limit == 0 {
		limit = DefaultSearchLimit
	}
	if limit < 1 || limit > MaxSearchLimit {
		return SearchResult{}, validation("limit must be between 1 and 200")
	}
	if args.Offset < 0 || args.Offset > MaxOffset {
		return SearchResult{}, validation("offset must be between 0 and 1000000")
	}
	switch args.MediaType {
	case "", "image", "video", "other":
	default:
		return SearchResult{}, validation("media_type must be image, video, or other")
	}
	if args.AlbumID != "" {
		if err := checkIdentifier("album_id", args.AlbumID); err != nil {
			return SearchResult{}, err
		}
	}
	if !args.From.IsZero() && !args.To.IsZero() && args.From.After(args.To) {
		return SearchResult{}, validation("from must not be after to")
	}
	wire := searchArgs{Limit: limit, Offset: args.Offset, IncludeLocation: args.IncludeLocation}
	wire.From = momentText(args.From)
	wire.To = momentText(args.To)
	wire.AlbumID = args.AlbumID
	wire.MediaType = args.MediaType
	wire.Favorite = args.Favorite
	var result SearchResult
	if err := c.helper.Call(ctx, OpSearchAssets, wire, false, &result); err != nil {
		return SearchResult{}, err
	}
	if len(result.Assets) > limit {
		return SearchResult{}, protocol("the Photos helper returned more assets than the limit")
	}
	if result.Assets == nil {
		result.Assets = []Asset{}
	}
	for _, asset := range result.Assets {
		if !args.IncludeLocation && asset.Location != nil {
			return SearchResult{}, protocol("the Photos helper returned a location that was not requested")
		}
	}
	return result, nil
}

// Asset returns the metadata of one asset.
func (c *Client) Asset(ctx context.Context, id string, includeLocation bool) (Asset, error) {
	if err := checkIdentifier("id", id); err != nil {
		return Asset{}, err
	}
	args := assetArgs{ID: id, IncludeLocation: includeLocation}
	var result AssetResult
	if err := c.helper.Call(ctx, OpGetAsset, args, false, &result); err != nil {
		return Asset{}, err
	}
	if result.Asset.ID != id {
		return Asset{}, protocol("the Photos helper returned another asset")
	}
	if !includeLocation && result.Asset.Location != nil {
		return Asset{}, protocol("the Photos helper returned a location that was not requested")
	}
	return result.Asset, nil
}

// Export returns one downscaled JPEG of an asset.
func (c *Client) Export(ctx context.Context, id string, maxPixels int) (Export, error) {
	if err := checkIdentifier("id", id); err != nil {
		return Export{}, err
	}
	if maxPixels == 0 {
		maxPixels = DefaultMaxPixels
	}
	if maxPixels < MinMaxPixels || maxPixels > MaxMaxPixels {
		return Export{}, validation("max_pixels must be between 64 and 1024")
	}
	var export Export
	args := exportArgs{ID: id, MaxPixels: maxPixels}
	if err := c.helper.Call(ctx, OpExportAsset, args, false, &export); err != nil {
		return Export{}, err
	}
	if export.Asset.ID != id {
		return Export{}, protocol("the Photos helper returned another asset")
	}
	if export.Asset.Location != nil {
		return Export{}, protocol("the Photos helper returned a location that was not requested")
	}
	if export.MIMEType != "image/jpeg" {
		return Export{}, protocol("the Photos helper returned an unexpected image type")
	}
	if export.Bytes > MaxImageBytes || len(export.ImageBase64) > base64.StdEncoding.EncodedLen(MaxImageBytes) {
		return Export{}, protocol("the Photos helper returned an image above the export bound")
	}
	if export.Width <= 0 || export.Height <= 0 {
		return Export{}, protocol("the Photos helper returned an unexpected image size")
	}
	return export, nil
}

// UpdateFlags changes the favorite or hidden flag of one asset.
func (c *Client) UpdateFlags(ctx context.Context, args UpdateArgs) (Asset, error) {
	if err := checkIdentifier("id", args.ID); err != nil {
		return Asset{}, err
	}
	if args.Favorite == nil && args.Hidden == nil {
		return Asset{}, validation("favorite or hidden is required")
	}
	wire := updateArgs(args)
	var result AssetResult
	if err := c.helper.Call(ctx, OpUpdateAsset, wire, true, &result); err != nil {
		return Asset{}, err
	}
	if result.Asset.ID != args.ID {
		return Asset{}, protocol("the Photos helper returned another asset")
	}
	// No caller asked for a location. The change is done, so drop the location
	// instead of an error that would report the change as failed.
	result.Asset.Location = nil
	return result.Asset, nil
}

// CreateAlbum creates one album.
func (c *Client) CreateAlbum(ctx context.Context, title string) (Album, error) {
	if title == "" || len(title) > MaxTitleBytes {
		return Album{}, validation("title must be 1 to 255 bytes")
	}
	var result AlbumResult
	if err := c.helper.Call(ctx, OpCreateAlbum, titleArgs{Title: title}, true, &result); err != nil {
		return Album{}, err
	}
	if result.Album.ID == "" {
		return Album{}, protocol("the Photos helper returned an album without an identifier")
	}
	return result.Album, nil
}

// AddToAlbum adds one asset to one album.
func (c *Client) AddToAlbum(ctx context.Context, id, albumID string) (Album, error) {
	if err := checkIdentifier("id", id); err != nil {
		return Album{}, err
	}
	if err := checkIdentifier("album_id", albumID); err != nil {
		return Album{}, err
	}
	var result AlbumResult
	if err := c.helper.Call(ctx, OpAddToAlbum, addArgs{ID: id, AlbumID: albumID}, true, &result); err != nil {
		return Album{}, err
	}
	if result.Album.ID != albumID {
		return Album{}, protocol("the Photos helper returned another album")
	}
	return result.Album, nil
}

type listAlbumsArgs struct {
	Limit int    `json:"limit"`
	Kind  string `json:"kind,omitempty"`
}

type searchArgs struct {
	From            string `json:"from,omitempty"`
	To              string `json:"to,omitempty"`
	AlbumID         string `json:"album_id,omitempty"`
	MediaType       string `json:"media_type,omitempty"`
	Favorite        *bool  `json:"favorite,omitempty"`
	Limit           int    `json:"limit"`
	Offset          int    `json:"offset"`
	IncludeLocation bool   `json:"include_location"`
}

type assetArgs struct {
	ID              string `json:"id"`
	IncludeLocation bool   `json:"include_location"`
}

type exportArgs struct {
	ID        string `json:"id"`
	MaxPixels int    `json:"max_pixels"`
}

type updateArgs struct {
	ID       string `json:"id"`
	Favorite *bool  `json:"favorite,omitempty"`
	Hidden   *bool  `json:"hidden,omitempty"`
}

type titleArgs struct {
	Title string `json:"title"`
}

type addArgs struct {
	ID      string `json:"id"`
	AlbumID string `json:"album_id"`
}

// momentText formats one moment in the wire form: UTC RFC 3339 with
// milliseconds. A zero time encodes as an absent field.
func momentText(moment time.Time) string {
	if moment.IsZero() {
		return ""
	}
	return moment.UTC().Format("2006-01-02T15:04:05.000Z")
}

func checkIdentifier(key, value string) error {
	if value == "" {
		return validation(key + " must not be empty")
	}
	if len(value) > MaxIdentifierBytes {
		return validation(key + " must be at most 1024 bytes")
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.' || c == '_' || c == ':' || c == '@' || c == '+' || c == '=' || c == '/' || c == '-':
		default:
			return validation(key + " must be an identifier returned by a Photos tool")
		}
	}
	return nil
}

func validation(message string) *helperclient.Error {
	return &helperclient.Error{Code: helperclient.CodeValidation, Message: message}
}

func protocol(message string) *helperclient.Error {
	return helperclient.ProtocolError(helperclient.ReasonBadResponse, message)
}

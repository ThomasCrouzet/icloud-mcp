// Package music talks to the Apple Music domain of the signed macOS helper.
// The helper owns the MusicKit grant, the developer token, and the user token.
// This package owns the wire shape, the bounds, and the client. It never opens
// a network connection and never sees a token: each call makes the helper
// contact Apple Music servers.
//
// The server cannot undo a write. Apple Music has no public call that renames
// a playlist, removes a track, or deletes a playlist.
package music

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
)

// Domain is the wire name of the Music domain in the helper.
const Domain = "music"

// ProtocolVersion is the helper protocol version that this package speaks.
const ProtocolVersion = helperclient.ProtocolVersion

// Operation names.
const (
	OpStatus         = "status"
	OpRequestAccess  = "request_access"
	OpListPlaylists  = "list_playlists"
	OpGetPlaylist    = "get_playlist"
	OpSearchLibrary  = "search_library"
	OpSearchCatalog  = "search_catalog"
	OpRecentlyPlayed = "recently_played"
	OpCreatePlaylist = "create_playlist"
	OpAddTracks      = "add_tracks"
)

// Bounds of the Music domain. They match the helper. The page sizes follow the
// documented limits of the Apple Music API and stay unverified until the live
// probe of issue 340.
const (
	DefaultPlaylistLimit = 25
	MaxPlaylistLimit     = 100
	DefaultTrackLimit    = 100
	MaxTrackLimit        = 100
	DefaultSearchLimit   = 10
	MaxSearchLimit       = 25
	DefaultRecentLimit   = 10
	MaxRecentLimit       = 30
	MaxSongIDs           = 50
	MaxOffset            = 100_000
	MaxNameBytes         = 256
	MaxDescriptionBytes  = 1024
	MaxSearchTextBytes   = 256
	MaxIdentifierBytes   = 64
	// HelperWorkBudget is the work budget that the helper socket server gives
	// a Music call. It stays below machelper.DefaultExchangeTimeout (15 s), so
	// the helper answers timeout before the client ends the exchange.
	HelperWorkBudget = 12 * time.Second
)

// Authorization values reported by status.
const (
	AuthorizationAuthorized    = "authorized"
	AuthorizationNotDetermined = "not_determined"
	AuthorizationDenied        = "denied"
	AuthorizationRestricted    = "restricted"
)

// Kinds of a search.
const (
	KindSong   = "song"
	KindAlbum  = "album"
	KindArtist = "artist"
)

// Status is the helper status of the Music domain.
type Status = helperclient.Status

// Playlist is one library playlist. CanEdit is false or null for a playlist
// that Apple Music does not let the helper change.
type Playlist struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Description  *string `json:"description"`
	CanEdit      *bool   `json:"can_edit"`
	DateAdded    *string `json:"date_added"`
	LastModified *string `json:"last_modified"`
	TrackCount   *int64  `json:"track_count"`
}

// Entry is one song, album, or artist of the library, the catalog, or the
// play history. Source is "library" or "catalog".
type Entry struct {
	ID              string   `json:"id"`
	Kind            string   `json:"kind"`
	Title           string   `json:"title"`
	Artist          *string  `json:"artist"`
	Album           *string  `json:"album"`
	DurationSeconds *float64 `json:"duration_seconds"`
	CatalogID       *string  `json:"catalog_id"`
	Source          string   `json:"source"`
}

// PlaylistsResult is one page of playlists.
type PlaylistsResult struct {
	Playlists  []Playlist `json:"playlists"`
	Truncated  bool       `json:"truncated"`
	NextCursor string     `json:"next_cursor,omitempty"`
}

// PlaylistDetail is one playlist with one page of its tracks.
type PlaylistDetail struct {
	Playlist   Playlist `json:"playlist"`
	Tracks     []Entry  `json:"tracks"`
	Truncated  bool     `json:"truncated"`
	NextCursor string   `json:"next_cursor,omitempty"`
}

// EntriesResult is the result of a search or of the play history.
type EntriesResult struct {
	Items []Entry `json:"items"`
}

// WriteResult is the result of a write. Confirmed is true only when the helper
// read the change back from Apple Music. A reply of Apple Music without a body
// is not a confirmation.
type WriteResult struct {
	Playlist  Playlist `json:"playlist"`
	Added     int      `json:"added"`
	Confirmed bool     `json:"confirmed"`
}

// ListArgs selects one page of a list.
type ListArgs struct {
	Limit  int
	Cursor string
}

// SearchArgs selects one search.
type SearchArgs struct {
	Text  string
	Kind  string
	Limit int
}

// CreateArgs describes one new playlist. SongIDs are catalog identifiers.
type CreateArgs struct {
	Name        string
	Description string
	SongIDs     []string
}

// AddArgs describes one add to a playlist. SongIDs are catalog identifiers.
type AddArgs struct {
	ID      string
	SongIDs []string
}

// Client is the Music client of the helper. It is safe for concurrent use.
type Client struct {
	helper *helperclient.Client
}

// NewClient returns a Music client with an injected launcher and verifier.
func NewClient(options helperclient.Options) *Client {
	options.Domain = Domain
	return &Client{helper: helperclient.NewClient(options)}
}

// NewDefaultClient returns the production Music client of this platform. On a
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

// Status returns the helper status. It never needs the Music grant.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var status Status
	err := c.helper.Call(ctx, OpStatus, nil, false, &status)
	return status, err
}

// RequestAccess asks macOS for the Music grant. The helper allows it only when
// it was started with --request-access.
func (c *Client) RequestAccess(ctx context.Context) (Status, error) {
	var status Status
	err := c.helper.Call(ctx, OpRequestAccess, nil, false, &status)
	return status, err
}

// ListPlaylists returns one page of library playlists.
func (c *Client) ListPlaylists(ctx context.Context, args ListArgs) (PlaylistsResult, error) {
	limit, cursor, err := page(args, DefaultPlaylistLimit, MaxPlaylistLimit)
	if err != nil {
		return PlaylistsResult{}, err
	}
	var result PlaylistsResult
	if err := c.helper.Call(ctx, OpListPlaylists, pageArgs{Limit: limit, Cursor: cursor}, false, &result); err != nil {
		return PlaylistsResult{}, err
	}
	if len(result.Playlists) > limit {
		return PlaylistsResult{}, protocol("the Music helper returned more playlists than the limit")
	}
	if result.Playlists == nil {
		result.Playlists = []Playlist{}
	}
	return result, nil
}

// Playlist returns one playlist with one page of its tracks.
func (c *Client) Playlist(ctx context.Context, id string, args ListArgs) (PlaylistDetail, error) {
	if err := checkIdentifier("id", id); err != nil {
		return PlaylistDetail{}, err
	}
	limit, cursor, err := page(args, DefaultTrackLimit, MaxTrackLimit)
	if err != nil {
		return PlaylistDetail{}, err
	}
	var result PlaylistDetail
	wire := playlistArgs{ID: id, Limit: limit, Cursor: cursor}
	if err := c.helper.Call(ctx, OpGetPlaylist, wire, false, &result); err != nil {
		return PlaylistDetail{}, err
	}
	if result.Playlist.ID != id {
		return PlaylistDetail{}, protocol("the Music helper returned another playlist")
	}
	if len(result.Tracks) > limit {
		return PlaylistDetail{}, protocol("the Music helper returned more tracks than the limit")
	}
	if result.Tracks == nil {
		result.Tracks = []Entry{}
	}
	return result, nil
}

// SearchLibrary searches the songs, albums, or artists of the library.
func (c *Client) SearchLibrary(ctx context.Context, args SearchArgs) (EntriesResult, error) {
	return c.search(ctx, OpSearchLibrary, args)
}

// SearchCatalog searches the Apple Music catalog.
func (c *Client) SearchCatalog(ctx context.Context, args SearchArgs) (EntriesResult, error) {
	return c.search(ctx, OpSearchCatalog, args)
}

func (c *Client) search(ctx context.Context, op string, args SearchArgs) (EntriesResult, error) {
	text := strings.TrimSpace(args.Text)
	if text == "" {
		return EntriesResult{}, validation("text is required")
	}
	if err := checkText("text", text, MaxSearchTextBytes); err != nil {
		return EntriesResult{}, err
	}
	kind := args.Kind
	if kind == "" {
		kind = KindSong
	}
	switch kind {
	case KindSong, KindAlbum, KindArtist:
	default:
		return EntriesResult{}, validation("kind must be song, album, or artist")
	}
	limit, err := bound("limit", args.Limit, DefaultSearchLimit, MaxSearchLimit)
	if err != nil {
		return EntriesResult{}, err
	}
	var result EntriesResult
	if err := c.helper.Call(ctx, op, searchArgs{Text: text, Kind: kind, Limit: limit}, false, &result); err != nil {
		return EntriesResult{}, err
	}
	return checkEntries(result, limit)
}

// RecentlyPlayed returns the recent play history.
func (c *Client) RecentlyPlayed(ctx context.Context, limit int) (EntriesResult, error) {
	limit, err := bound("limit", limit, DefaultRecentLimit, MaxRecentLimit)
	if err != nil {
		return EntriesResult{}, err
	}
	var result EntriesResult
	if err := c.helper.Call(ctx, OpRecentlyPlayed, limitArgs{Limit: limit}, false, &result); err != nil {
		return EntriesResult{}, err
	}
	return checkEntries(result, limit)
}

// CreatePlaylist creates one library playlist, optionally with catalog songs.
// The helper sends the write once. A playlist cannot be deleted through the
// API, so the user removes a mistaken one in the Music app.
func (c *Client) CreatePlaylist(ctx context.Context, args CreateArgs) (WriteResult, error) {
	name := strings.TrimSpace(args.Name)
	if name == "" {
		return WriteResult{}, validation("name is required")
	}
	if err := checkText("name", name, MaxNameBytes); err != nil {
		return WriteResult{}, err
	}
	if args.Description != "" {
		if err := checkText("description", args.Description, MaxDescriptionBytes); err != nil {
			return WriteResult{}, err
		}
	}
	if err := checkSongIDs(args.SongIDs, false); err != nil {
		return WriteResult{}, err
	}
	wire := createArgs{Name: name, Description: args.Description, SongIDs: args.SongIDs}
	var result WriteResult
	if err := c.helper.Call(ctx, OpCreatePlaylist, wire, true, &result); err != nil {
		return WriteResult{}, err
	}
	if result.Playlist.ID == "" || checkIdentifier("id", result.Playlist.ID) != nil {
		return WriteResult{}, unknownOutcome("the Music helper returned a playlist without a valid identifier")
	}
	if result.Added != len(args.SongIDs) {
		return WriteResult{}, unknownOutcome("the Music helper returned another song count")
	}
	return result, nil
}

// AddTracks adds catalog songs to one library playlist. The helper reads
// canEdit first and sends the write once. The live probe of 2026-12-22 saw
// status 500 and code 50001 for an unknown identifier with no change to the
// count, but another response is possible, so the helper checks every
// identifier first.
func (c *Client) AddTracks(ctx context.Context, args AddArgs) (WriteResult, error) {
	if err := checkIdentifier("id", args.ID); err != nil {
		return WriteResult{}, err
	}
	if err := checkSongIDs(args.SongIDs, true); err != nil {
		return WriteResult{}, err
	}
	var result WriteResult
	if err := c.helper.Call(ctx, OpAddTracks, addArgsWire(args), true, &result); err != nil {
		return WriteResult{}, err
	}
	if result.Playlist.ID != args.ID {
		return WriteResult{}, unknownOutcome("the Music helper returned another playlist; read the playlist before a retry")
	}
	if result.Added != len(args.SongIDs) {
		return WriteResult{}, unknownOutcome("the Music helper returned another song count; read the playlist before a retry")
	}
	return result, nil
}

type pageArgs struct {
	Limit  int    `json:"limit"`
	Cursor string `json:"cursor,omitempty"`
}

type playlistArgs struct {
	ID     string `json:"id"`
	Limit  int    `json:"limit"`
	Cursor string `json:"cursor,omitempty"`
}

type limitArgs struct {
	Limit int `json:"limit"`
}

type searchArgs struct {
	Text  string `json:"text"`
	Kind  string `json:"kind"`
	Limit int    `json:"limit"`
}

type createArgs struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	SongIDs     []string `json:"song_ids,omitempty"`
}

type addWire struct {
	ID      string   `json:"id"`
	SongIDs []string `json:"song_ids"`
}

func addArgsWire(args AddArgs) addWire { return addWire(args) }

func page(args ListArgs, fallback, maximum int) (int, string, error) {
	limit, err := bound("limit", args.Limit, fallback, maximum)
	if err != nil {
		return 0, "", err
	}
	if args.Cursor == "" {
		return limit, "", nil
	}
	if !ValidCursor(args.Cursor) {
		return 0, "", validation("cursor must be one that a Music tool returned")
	}
	return limit, args.Cursor, nil
}

// ValidCursor reports whether cursor has the form that the helper issues: the
// letter c and a decimal offset without a leading zero.
func ValidCursor(cursor string) bool {
	if len(cursor) < 2 || len(cursor) > 16 || cursor[0] != 'c' {
		return false
	}
	digits := cursor[1:]
	if len(digits) > 1 && digits[0] == '0' {
		return false
	}
	value := 0
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return false
		}
		value = value*10 + int(digits[i]-'0')
		if value > MaxOffset {
			return false
		}
	}
	return true
}

func bound(key string, value, fallback, maximum int) (int, error) {
	if value == 0 {
		return fallback, nil
	}
	if value < 1 || value > maximum {
		return 0, validation(key + " must be between 1 and " + itoa(maximum))
	}
	return value, nil
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	var digits [20]byte
	i := len(digits)
	for value > 0 {
		i--
		digits[i] = byte('0' + value%10)
		value /= 10
	}
	return string(digits[i:])
}

func checkEntries(result EntriesResult, limit int) (EntriesResult, error) {
	if len(result.Items) > limit {
		return EntriesResult{}, protocol("the Music helper returned more items than the limit")
	}
	if result.Items == nil {
		result.Items = []Entry{}
	}
	return result, nil
}

func checkSongIDs(ids []string, required bool) error {
	if required && len(ids) == 0 {
		return validation("song_ids must hold at least one identifier")
	}
	if len(ids) > MaxSongIDs {
		return validation("song_ids holds at most " + itoa(MaxSongIDs) + " identifiers")
	}
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if err := checkIdentifier("song_ids", id); err != nil {
			return err
		}
		if _, repeated := seen[id]; repeated {
			return validation("song_ids repeats an identifier")
		}
		seen[id] = struct{}{}
	}
	return nil
}

// checkText bounds a caller text. It never echoes the text in the message.
func checkText(key, value string, maxBytes int) error {
	if len(value) > maxBytes {
		return validation(key + " must be at most " + itoa(maxBytes) + " bytes")
	}
	if !utf8.ValidString(value) {
		return validation(key + " must be valid UTF-8")
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return validation(key + " must not hold control characters")
		}
	}
	return nil
}

// checkIdentifier accepts the characters of an Apple Music identifier. An
// identifier goes into a request path, so no slash or query character passes.
func checkIdentifier(key, value string) error {
	if value == "" {
		return validation(key + " must not be empty")
	}
	if len(value) > MaxIdentifierBytes {
		return validation(key + " must be at most " + itoa(MaxIdentifierBytes) + " bytes")
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.' || c == '_' || c == '-':
		default:
			return validation(key + " must be an identifier returned by a Music tool")
		}
	}
	return nil
}

// ValidIdentifier reports whether value is an Apple Music identifier.
func ValidIdentifier(value string) bool { return checkIdentifier("id", value) == nil }

func validation(message string) *helperclient.Error {
	return &helperclient.Error{Code: helperclient.CodeValidation, Message: message}
}

func protocol(message string) *helperclient.Error {
	return helperclient.ProtocolError(helperclient.ReasonBadResponse, message)
}

// unknownOutcome reports a write that ran in the helper but whose answer does
// not match the request. The caller must read the playlist before a retry.
func unknownOutcome(message string) *helperclient.Error {
	return &helperclient.Error{Code: helperclient.CodeOutcomeUnknown, Message: message}
}

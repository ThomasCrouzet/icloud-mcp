package photos

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
)

// Bounds of a staged import. The model is the one of Mail attachments: the
// file arrives in base64 chunks and stays in server memory. The size bound is
// lower, because the import sends the whole file in one helper request line.
const (
	// MaxImportBytes bounds one staged file. Its base64 form, with the longest
	// file name and album identifier, fits in helperclient.MaxRequestBytes.
	MaxImportBytes = 1 << 20
	// MaxStageChunkBase64 bounds one chunk, as for a Mail attachment.
	MaxStageChunkBase64 = 512 << 10
	// MaxStagedFiles bounds the staged files, and so the staging memory.
	MaxStagedFiles = 4
	// StagedFileTTL is the life of a staged file after its last chunk. A timer
	// drops the file then, so its content does not wait for another call.
	StagedFileTTL = 30 * time.Minute
	// MaxFilenameBytes bounds the file name.
	MaxFilenameBytes = 255
)

// ImportTypes lists the content types that the helper imports.
var ImportTypes = []string{"image/jpeg", "image/heic", "image/png", "video/mp4", "video/quicktime"}

// StageArgs appends one base64 chunk to a staged file. An empty Handle starts
// a new file and needs Filename and ContentType.
type StageArgs struct {
	Handle      string
	Filename    string
	ContentType string
	Data        string
}

// StageResult reports the staged file after one chunk.
type StageResult struct {
	Handle      string    `json:"handle"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"content_type"`
	Size        int       `json:"size"`
	SHA256      string    `json:"sha256"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// ImportArgs imports one staged file. AlbumID is optional.
type ImportArgs struct {
	Handle  string
	AlbumID string
}

// ImportResult is the new asset, and its album when the caller named one.
type ImportResult struct {
	Asset Asset  `json:"asset"`
	Album *Album `json:"album,omitempty"`
}

// Uncertain reports whether a failed write can have changed the library. Each
// other failure is a refusal that came before the change request.
func Uncertain(err error) bool {
	typed := AsError(err)
	return typed == nil || typed.Code == CodeOutcomeUnknown || typed.Code == CodeInternal
}

// Stage appends one chunk to a file in server memory. Nothing reaches the
// helper, the disk, or the library.
func (c *Client) Stage(_ context.Context, args StageArgs) (StageResult, error) {
	return c.staging.add(args, time.Now())
}

// StagedFile names one staged file for a confirmation prompt.
type StagedFile struct {
	Filename    string
	ContentType string
}

// Staged returns the name and the type of a staged file, as its first chunk
// set them. No later chunk can change them.
func (c *Client) Staged(handle string) (StagedFile, bool) {
	return c.staging.name(handle, time.Now())
}

// Import sends one staged file to the helper, which checks the content and
// imports it. A file that can have reached the library is released, so a
// repeat of the call cannot import it again. A refused file stays staged.
func (c *Client) Import(ctx context.Context, args ImportArgs) (ImportResult, error) {
	if args.AlbumID != "" {
		if err := checkIdentifier("album_id", args.AlbumID); err != nil {
			return ImportResult{}, err
		}
	}
	file, err := c.staging.reserve(args.Handle, time.Now())
	if err != nil {
		return ImportResult{}, err
	}
	release := true
	defer func() { c.staging.finish(args.Handle, release, time.Now()) }()
	reply := importReply{albumID: args.AlbumID, mediaType: strings.SplitN(file.contentType, "/", 2)[0]}
	err = c.helper.Call(ctx, OpImportAsset, importArgs{
		Data:     base64.StdEncoding.EncodeToString(file.data),
		Filename: file.filename, ContentType: file.contentType, AlbumID: args.AlbumID,
	}, true, &reply)
	if err != nil {
		release = Uncertain(err)
		return ImportResult{}, err
	}
	// No caller asked for a location, and the change is done.
	reply.Asset.Location = nil
	return reply.ImportResult, nil
}

// RemoveFromAlbum takes one asset out of one personal album. The asset stays
// in the library.
func (c *Client) RemoveFromAlbum(ctx context.Context, id, albumID string) (Album, error) {
	if err := checkIdentifier("id", id); err != nil {
		return Album{}, err
	}
	if err := checkIdentifier("album_id", albumID); err != nil {
		return Album{}, err
	}
	reply := removeReply{albumID: albumID}
	if err := c.helper.Call(ctx, OpRemoveFromAlbum, addArgs{ID: id, AlbumID: albumID}, true, &reply); err != nil {
		return Album{}, err
	}
	return reply.Album, nil
}

type importArgs struct {
	Data        string `json:"data"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	AlbumID     string `json:"album_id,omitempty"`
}

// importReply checks the confirmation against the request. A reply that does
// not match proves no success, so the shared client reports outcome_unknown.
type importReply struct {
	ImportResult
	albumID   string
	mediaType string
}

func (r *importReply) Check() error {
	if r.Asset.ID == "" || r.Asset.MediaType != r.mediaType {
		return errors.New("the asset does not match the import")
	}
	if (r.Album == nil) != (r.albumID == "") || r.Album != nil && r.Album.ID != r.albumID {
		return errors.New("the album does not match the import")
	}
	return nil
}

type removeReply struct {
	AlbumResult
	albumID string
}

func (r *removeReply) Check() error {
	if r.Album.ID != r.albumID {
		return errors.New("the album does not match the removal")
	}
	return nil
}

// stagingStore keeps the staged files in memory only, each until its deadline.
type stagingStore struct {
	mu    sync.Mutex
	files map[string]*stagedFile
}

type stagedFile struct {
	filename    string
	contentType string
	data        []byte
	expires     time.Time
	// timer drops the file at expires. Each chunk replaces it.
	timer *time.Timer
	// reserved is true while an import uses the file.
	reserved bool
}

func (s *stagingStore) add(args StageArgs, now time.Time) (StageResult, error) {
	if args.Data == "" || len(args.Data) > MaxStageChunkBase64 {
		return StageResult{}, validation("data must be a base64 chunk of 1 to 524288 characters")
	}
	chunk, err := base64.StdEncoding.Strict().DecodeString(args.Data)
	if err != nil || len(chunk) == 0 {
		return StageResult{}, validation("data must be standard padded base64")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(now)
	handle, file := args.Handle, s.files[args.Handle]
	if handle == "" {
		if err := checkFilename(args.Filename); err != nil {
			return StageResult{}, err
		}
		if !slices.Contains(ImportTypes, args.ContentType) {
			return StageResult{}, validation("content_type must be one of " + strings.Join(ImportTypes, ", "))
		}
		if len(s.files) >= MaxStagedFiles {
			return StageResult{}, &helperclient.Error{
				Code: CodeRateLimited, Retryable: true,
				Message: "too many staged files; import one or wait for expiry",
			}
		}
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			return StageResult{}, &helperclient.Error{Code: CodeInternal, Message: "could not create a staging handle"}
		}
		handle = "stg_" + hex.EncodeToString(random[:])
		file = &stagedFile{filename: args.Filename, contentType: args.ContentType}
	} else {
		switch {
		case file == nil:
			return StageResult{}, unknownHandle()
		case file.reserved:
			return StageResult{}, fileInUse()
		case args.Filename != "" && args.Filename != file.filename,
			args.ContentType != "" && args.ContentType != file.contentType:
			return StageResult{}, validation("a later chunk must not change filename or content_type")
		}
	}
	if len(file.data)+len(chunk) > MaxImportBytes {
		return StageResult{}, &helperclient.Error{Code: CodePayloadTooLarge, Message: "the staged file exceeds the 1 MiB size limit"}
	}
	file.data = append(file.data, chunk...)
	s.setDeadlineLocked(handle, file, now)
	if s.files == nil {
		s.files = make(map[string]*stagedFile)
	}
	s.files[handle] = file
	sum := sha256.Sum256(file.data)
	return StageResult{
		Handle: handle, Filename: file.filename, ContentType: file.contentType,
		Size: len(file.data), SHA256: hex.EncodeToString(sum[:]), ExpiresAt: file.expires.UTC(),
	}, nil
}

// reserve gives one import the file. A reserved file takes no chunk and no
// other import, so its data does not change until finish.
func (s *stagingStore) reserve(handle string, now time.Time) (*stagedFile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(now)
	file := s.files[handle]
	if file == nil {
		return nil, unknownHandle()
	}
	if file.reserved {
		return nil, fileInUse()
	}
	file.reserved = true
	return file, nil
}

// finish ends the reservation. It drops the file when release is true, or when
// the deadline passed during the import.
func (s *stagingStore) finish(handle string, release bool, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	file := s.files[handle]
	if file == nil {
		return
	}
	file.reserved = false
	if release {
		s.dropLocked(handle, file)
	}
	s.expireLocked(now)
}

func (s *stagingStore) name(handle string, now time.Time) (StagedFile, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(now)
	file := s.files[handle]
	if file == nil {
		return StagedFile{}, false
	}
	return StagedFile{Filename: file.filename, ContentType: file.contentType}, true
}

// setDeadlineLocked starts the life of the file again. A timer that fired
// before the lock was free finds a later deadline and drops nothing.
func (s *stagingStore) setDeadlineLocked(handle string, file *stagedFile, now time.Time) {
	if file.timer != nil {
		file.timer.Stop()
	}
	file.expires = now.Add(StagedFileTTL)
	file.timer = time.AfterFunc(StagedFileTTL, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.expireLocked(time.Now())
	})
}

// expireLocked drops each file whose deadline passed. An import keeps its
// reserved file, and finish drops it then.
func (s *stagingStore) expireLocked(now time.Time) {
	for handle, file := range s.files {
		if !file.reserved && !now.Before(file.expires) {
			s.dropLocked(handle, file)
		}
	}
}

func (s *stagingStore) dropLocked(handle string, file *stagedFile) {
	file.timer.Stop()
	delete(s.files, handle)
}

func unknownHandle() error {
	return &helperclient.Error{
		Code: CodeNotFound, Reason: ReasonStagedFileMissing,
		Message: "the staging handle is unknown, expired, or already used by an import",
	}
}

func fileInUse() error {
	return &helperclient.Error{Code: CodeConflict, Message: "the staged file is in use by another import"}
}

// checkFilename accepts a plain name. PhotoKit stores any name unchanged, a
// path included. The colon is a separator in the macOS file dialogs. A format
// character (Cf) is invisible or reorders the text, so a name could show as
// another one. The helper applies the same rule, and both test suites read the
// table helper/macos/Tests/Fixtures/photo_filenames.json.
func checkFilename(name string) error {
	refused := name == "" || len(name) > MaxFilenameBytes || !utf8.ValidString(name) ||
		name == "." || name == ".." || strings.TrimSpace(name) != name ||
		strings.ContainsFunc(name, func(r rune) bool {
			return strings.ContainsRune(`/\:`, r) || unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp)
		})
	if refused {
		return validation("filename must be a plain name of 1 to 255 bytes without a path separator, a control or format character, or outer white space")
	}
	return nil
}

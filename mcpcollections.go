package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/elianiva/meiro/internal/mcpcontrol"
	"github.com/elianiva/meiro/youtube"
)

const (
	mcpLibraryTimeout = 20 * time.Second
	mcpCursorTTL      = 2 * time.Minute
	mcpCursorLimit    = 8
	// playlist_add reads the destination before writing, to skip tracks the
	// playlist already holds. This bounds that read.
	mcpPlaylistScanPages = 10
)

var (
	mcpAlbumID             = regexp.MustCompile(`^MPR[A-Za-z0-9_-]{1,197}$`)
	mcpPlaylistID          = regexp.MustCompile(`^(VL)?PL[A-Za-z0-9_-]+$`)
	mcpAlbumAudioID        = regexp.MustCompile(`^OLAK5uy_[A-Za-z0-9_-]{1,192}$`)
	errMCPLibraryAccess    = errors.New("enable Settings > Desktop > Allow library and playlist access")
	errMCPLibraryReenable  = errors.New("YouTube Music paused library requests. Turn library and playlist access off and on to resume")
	errMCPLibrarySession   = errors.New("sign in to YouTube Music with an active channel to use library and playlist tools")
	errMCPLibraryStale     = errors.New("library access or the active session changed. Read again after access is restored")
	errMCPLibraryScanLimit = errors.New("collection scan exceeded 100 pages or 5000 rows")
	errMCPLibraryCursor    = errors.New("invalid or expired cursor. Start again without a cursor")
	errMCPLibraryBusy      = errors.New("a write for this account or collection is already in progress. Try again when it finishes")
	errMCPLibraryUnknown   = errors.New("the write outcome could not be verified. Check the collection in Meiro or YouTube Music before retrying")
	errMCPLibraryTarget    = errors.New("YouTube Music did not provide a matching save target for this collection")
)

type mcpLibraryInput struct {
	tool               string
	collectionArgument string
	Kind               string   `json:"kind"`
	Limit              int      `json:"limit"`
	Cursor             *string  `json:"cursor"`
	CollectionID       string   `json:"collection_id"`
	PlaylistID         string   `json:"playlist_id"`
	Title              string   `json:"title"`
	Videos             []string `json:"video_ids"`
}

func (in mcpLibraryInput) read() bool {
	return in.tool == "library_list" || in.tool == "collection_tracks"
}

func normalizeMCPLibraryID(id string) (string, string) {
	switch {
	case mcpAlbumID.MatchString(id):
		return id, "album"
	case len(id) <= 200 && mcpPlaylistID.MatchString(id):
		return strings.TrimPrefix(id, "VL"), "playlist"
	default:
		return "", ""
	}
}

func readMCPLibraryInput(name string, raw json.RawMessage) (mcpLibraryInput, error) {
	in := mcpLibraryInput{tool: name, Kind: "playlists", Limit: 20}
	if err := mcpcontrol.DecodeArgs(name, raw, &in); err != nil {
		return in, err
	}
	switch name {
	case "library_list":
		if in.Kind != "playlists" && in.Kind != "albums" && in.Kind != "all" {
			return in, errors.New("use playlists, albums or all for kind")
		}
	case "collection_tracks", "library_save":
		in.collectionArgument = in.CollectionID
		var kind string
		in.CollectionID, kind = normalizeMCPLibraryID(in.CollectionID)
		if kind == "" {
			return in, errors.New("provide a supported album or playlist collection_id")
		}
	case "playlist_create":
		in.Title = strings.TrimSpace(in.Title)
		if in.Title == "" || utf8.RuneCountInString(in.Title) > 150 || strings.ContainsAny(in.Title, "<>") {
			return in, errors.New("title must have 1 to 150 characters after trimming and cannot contain < or >")
		}
	case "playlist_add":
		var kind string
		in.PlaylistID, kind = normalizeMCPLibraryID(in.PlaylistID)
		if kind != "playlist" {
			return in, errors.New("provide a supported playlist_id")
		}
	}
	if in.read() && (in.Limit < 1 || in.Limit > 50) {
		return in, errors.New("use a limit from 1 to 50")
	}
	if in.Cursor != nil && (len(*in.Cursor) == 0 || len(*in.Cursor) > 128) {
		return in, errMCPLibraryCursor
	}
	maxVideos := 50
	if name == "playlist_add" {
		maxVideos = 25
	}
	if in.Videos != nil && (len(in.Videos) < 1 || len(in.Videos) > maxVideos) {
		return in, fmt.Errorf("provide 1 to %d video_ids", maxVideos)
	}
	seen := make(map[string]bool, len(in.Videos))
	for _, id := range in.Videos {
		if !mcpID.MatchString(id) || seen[id] {
			return in, errors.New("video_ids must be unique YouTube video IDs")
		}
		seen[id] = true
	}
	return in, nil
}

type mcpLibraryState struct {
	active         map[*mcpLibraryOp]struct{}
	write          *mcpLibraryOp
	cursors        map[string]*mcpLibraryCursor
	scanGeneration uint64
	limits         [5]mcpcontrol.Limiter
	pauseUntil     time.Time
	reenable       bool
}

type mcpLibraryOp struct {
	input          mcpLibraryInput
	session        *session
	ctx            context.Context
	cancel         context.CancelFunc
	result         chan mcpReply
	sent           chan struct{}
	writeKey       string
	scan           *mcpLibraryCursor
	scanGeneration uint64
}

func (op *mcpLibraryOp) mayHaveWritten() bool {
	select {
	case <-op.sent:
		return true
	default:
		return false
	}
}

func (a *app) clearMCPLibraryConsent() {
	if a.settings.MCPLibraryPlaylistAccess {
		a.settings.MCPLibraryPlaylistAccess = false
		a.bindMCPLibraryChannel()
		a.saveSettings()
	}
}

func (a *app) bindMCPLibraryChannel() {
	a.settings.MCPLibraryChannelID = ""
	if a.settings.MCPLibraryPlaylistAccess && a.account.session != nil {
		a.settings.MCPLibraryChannelID = a.account.session.details.ChannelID
	}
}

func (a *app) mcpLibrarySettingsChanged() {
	a.cancelMCPLibrary()
	state := &a.mcpLibrary
	if a.settings.MCPControl && a.settings.MCPLibraryPlaylistAccess && !time.Now().Before(state.pauseUntil) {
		state.reenable = false
	}
}

func (a *app) cancelMCPLibrary() {
	state := &a.mcpLibrary
	state.clearScans()
	for op := range state.active {
		if op.mayHaveWritten() {
			a.notice = errMCPLibraryUnknown.Error()
		}
		op.cancel()
	}
}

func (state *mcpLibraryState) clearScans() {
	clear(state.cursors)
	state.scanGeneration++
}

func (a *app) mcpLibraryAccess() error {
	switch {
	case !a.settings.MCPControl:
		return errMCPDisabled
	case !a.settings.MCPLibraryPlaylistAccess:
		return errMCPLibraryAccess
	case a.account.session == nil || a.account.switching.busy():
		return errMCPLibrarySession
	default:
		return nil
	}
}

func (a *app) callMCPLibrary(ctx context.Context, name string, raw json.RawMessage) (any, error) {
	callCtx, abandon := context.WithCancel(ctx)
	defer abandon()
	sent := make(chan struct{})
	start, err := onMCPThread(callCtx, a, func() struct {
		op  *mcpLibraryOp
		err error
	} {
		op, err := a.startMCPLibrary(callCtx, name, raw, sent)
		if err != nil && !errors.Is(err, errMCPDisabled) {
			a.recordMCPAction(name, err)
		}
		return struct {
			op  *mcpLibraryOp
			err error
		}{op, err}
	})
	if err != nil {
		abandon()
		select {
		case <-sent:
			return nil, errMCPLibraryUnknown
		default:
			return nil, err
		}
	}
	if start.err != nil {
		return nil, start.err
	}
	op := start.op
	select {
	case reply := <-op.result:
		return reply.value, reply.err
	case <-op.ctx.Done():
		// Completion cancels the deadline after publishing the reply.
		select {
		case reply := <-op.result:
			return reply.value, reply.err
		default:
		}
		err = errMCPLibraryStale
		if ctx.Err() != nil {
			err = ctx.Err()
		} else if errors.Is(op.ctx.Err(), context.DeadlineExceeded) {
			err = errors.New("the library request timed out")
		}
	case <-a.stop:
		err = errMCPClosing
	}
	if op.mayHaveWritten() {
		return nil, errMCPLibraryUnknown
	}
	return nil, err
}

func (a *app) startMCPLibrary(parent context.Context, name string, raw json.RawMessage, sent chan struct{}) (*mcpLibraryOp, error) {
	if err := a.mcpLibraryAccess(); err != nil {
		return nil, err
	}
	in, err := readMCPLibraryInput(name, raw)
	if err != nil {
		return nil, err
	}
	state := &a.mcpLibrary
	now := time.Now()
	if wait := state.pauseUntil.Sub(now); wait > 0 {
		return nil, mcpLibraryWait(wait, state.reenable)
	}
	if state.reenable {
		return nil, errMCPLibraryReenable
	}
	scan, err := state.openScan(in, a.account.session, now)
	if err != nil {
		return nil, err
	}
	key := ""
	if !in.read() {
		if in.PlaylistID != "" {
			key = "playlist:" + in.PlaylistID
		} else if in.tool == "library_save" && mcpPlaylistID.MatchString(in.CollectionID) {
			key = "library:" + in.CollectionID
		}
		if state.write != nil || a.mcpCollectionWriteBusy(key) {
			return nil, errMCPLibraryBusy
		}
	}
	previousLimits := state.limits
	if err := state.charge(now, name); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(youtube.PrivateRequest(parent), mcpLibraryTimeout)
	op := &mcpLibraryOp{
		input: in, session: a.account.session, ctx: ctx, cancel: cancel,
		result: make(chan mcpReply, 1), sent: sent, writeKey: key, scan: scan, scanGeneration: state.scanGeneration,
	}
	if state.active == nil {
		state.active = make(map[*mcpLibraryOp]struct{})
	}
	state.active[op] = struct{}{}
	if scan != nil {
		scan.busy = true
	} else {
		state.write = op
	}
	spawn(a, func() mcpLibraryResult { return a.runMCPLibrary(op) }, func(result mcpLibraryResult) { //nolint:contextcheck // The session check follows the app lifecycle, not the MCP call.
		// playlist_create checks for a busy write before any request. The
		// other writes read YouTube Music first, so their budget stays used.
		if in.tool == "playlist_create" && errors.Is(result.err, errMCPLibraryBusy) {
			copy(state.limits[1:], previousLimits[1:])
		}
		a.finishMCPLibrary(op, result)
	})
	return op, nil
}

func (state *mcpLibraryState) charge(now time.Time, name string) error {
	limits := state.limits
	if name == "library_list" || name == "collection_tracks" {
		if wait := limits[0].AllowAfter(now, 6, 5*time.Second, 1); wait > 0 {
			return mcpLibraryWait(wait, false)
		}
	} else {
		index, count, gap := 2, 2, 15*time.Second
		switch name {
		case "playlist_add":
			index, count, gap = 3, 4, 10*time.Second
		case "library_save":
			index, count, gap = 4, 4, 10*time.Second
		}
		wait := max(limits[1].AllowAfter(now, 6, 5*time.Second, 1), limits[index].AllowAfter(now, count, gap, 1))
		if wait > 0 {
			return mcpLibraryWait(wait, false)
		}
	}
	state.limits = limits
	return nil
}

func mcpLibraryWait(wait time.Duration, reenable bool) error {
	message := fmt.Sprintf("wait %d seconds before another library or playlist request", (wait-1)/time.Second+1)
	if reenable {
		message += ", then turn library and playlist access off and on"
	}
	return mcpLibraryDelay(message)
}

type mcpLibraryDelay string

func (delay mcpLibraryDelay) Error() string { return string(delay) }

func (a *app) mcpCollectionWriteBusy(key string) bool {
	return key != "" && (a.writing[key] || a.playlistWriting[key] > 0)
}

func (a *app) authorizeMCPLibrary(op *mcpLibraryOp, key string, send bool) error {
	problem, err := onMCPThread(op.ctx, a, func() error {
		if a.account.session != op.session || a.mcpLibraryAccess() != nil {
			return errMCPLibraryStale
		}
		state := &a.mcpLibrary
		if wait := time.Until(state.pauseUntil); wait > 0 {
			return mcpLibraryWait(wait, state.reenable)
		}
		if state.reenable {
			return errMCPLibraryReenable
		}
		if a.mcpCollectionWriteBusy(key) {
			return errMCPLibraryBusy
		}
		op.writeKey = key
		if send {
			close(op.sent)
			a.invalidateMCPLibraryWrite()
		}
		return nil
	})
	if err != nil {
		return err
	}
	return problem
}

type mcpLibraryResult struct {
	page         *youtube.BrowseResult
	value        any
	createdID    string
	err          error
	verifyFailed bool
	saveTarget   string
}

func (a *app) runMCPLibrary(op *mcpLibraryOp) mcpLibraryResult {
	in, ctx, client := op.input, op.ctx, op.session.client
	if in.read() {
		page, err := op.scan.fetch(ctx, client, in)
		return mcpLibraryResult{page: page, err: err}
	}
	switch in.tool {
	case "playlist_create":
		if err := a.authorizeMCPLibrary(op, "", true); err != nil {
			return mcpLibraryResult{err: err}
		}
		id, err := client.CreatePlaylist(ctx, in.Title, in.Videos...)
		if err != nil {
			return mcpLibraryResult{err: err}
		}
		id, kind := normalizeMCPLibraryID(id)
		if kind != "playlist" {
			return mcpLibraryResult{err: errMCPLibraryUnknown}
		}
		return mcpLibraryResult{createdID: id, value: map[string]any{"playlist_id": id, "title": in.Title, "privacy": "PRIVATE", "submitted_count": len(in.Videos)}}
	case "playlist_add":
		// YouTube Music ignores the dedupe flag on the batch edit endpoint, so
		// tracks the playlist already holds are removed before the one write.
		page, err := client.PrivatePlaylistPage(ctx, in.PlaylistID)
		if err != nil {
			return mcpLibraryResult{err: err}
		}
		missing := mcpPlaylistMissing(page, in.Videos)
		for read := 1; page.ContinuationToken != "" && len(missing) > 0 && read < mcpPlaylistScanPages; read++ {
			page, err = client.CollectionTrackPage(ctx, in.PlaylistID, page.ContinuationToken, false)
			if err != nil {
				return mcpLibraryResult{err: err}
			}
			missing = mcpPlaylistMissing(page, missing)
		}
		skipped := len(in.Videos) - len(missing)
		zero, count := 0, skipped
		if len(missing) == 0 {
			// Every requested track is already in the playlist. No write is
			// sent and none is needed.
			return mcpLibraryResult{value: map[string]any{
				"playlist_id": in.PlaylistID, "submitted_count": len(in.Videos),
				"added_count": &zero, "skipped_duplicates": &count,
			}}
		}
		if err := a.authorizeMCPLibrary(op, "playlist:"+in.PlaylistID, true); err != nil {
			return mcpLibraryResult{err: err}
		}
		counts, err := client.AddPlaylistBatch(ctx, in.PlaylistID, missing)
		value := map[string]any{
			"playlist_id": in.PlaylistID, "submitted_count": len(in.Videos), "added_count": counts.Added,
		}
		if counts.Duplicates == nil {
			value["skipped_duplicates"] = (*int)(nil)
		} else {
			count = skipped + *counts.Duplicates
			value["skipped_duplicates"] = &count
		}
		return mcpLibraryResult{err: err, value: value}
	default:
		return a.runMCPLibrarySave(op)
	}
}

// mcpPlaylistMissing returns the wanted videos that the page does not hold.
func mcpPlaylistMissing(page *youtube.BrowseResult, wanted []string) []string {
	if len(wanted) == 0 {
		return nil
	}
	present := make(map[string]bool, len(page.Items))
	for _, item := range page.Items {
		present[item.VideoID] = true
	}
	missing := make([]string, 0, len(wanted))
	for _, video := range wanted {
		if !present[video] {
			missing = append(missing, video)
		}
	}
	return missing
}

func (a *app) runMCPLibrarySave(op *mcpLibraryOp) mcpLibraryResult {
	id, ctx, client := op.input.CollectionID, op.ctx, op.session.client
	_, kind := normalizeMCPLibraryID(id)
	title, library, err := client.CollectionSaveState(ctx, id, kind == "album")
	if err != nil {
		return mcpLibraryResult{err: err}
	}
	target := library.ID
	if (kind == "playlist" && target != id) || (kind == "album" && !mcpAlbumAudioID.MatchString(target)) {
		return mcpLibraryResult{err: errMCPLibraryTarget}
	}
	changed := !library.Saved
	if err := a.authorizeMCPLibrary(op, "library:"+target, changed); err != nil {
		return mcpLibraryResult{err: err}
	}
	if changed {
		if err := client.AddToLibrary(ctx, target); err != nil {
			return mcpLibraryResult{err: err}
		}
		_, verified, err := client.CollectionSaveState(ctx, id, kind == "album")
		if err != nil || !verified.Saved || verified.ID != target {
			return mcpLibraryResult{err: err, verifyFailed: true}
		}
	}
	return mcpLibraryResult{saveTarget: target, value: map[string]any{
		"collection_id": id, "title": clipMCPText(title), "saved": true, "changed": changed,
	}}
}

func (a *app) invalidateMCPLibraryWrite() {
	a.mcpLibrary.clearScans()
	a.pages.Clear()
	a.knownPlaylists = knownPlaylists{}
	a.dismissAddToPlaylist()
}

func (a *app) finishMCPLibrary(op *mcpLibraryOp, result mcpLibraryResult) {
	state := &a.mcpLibrary
	delete(state.active, op)
	if op.scan != nil {
		op.scan.busy = false
	} else {
		state.write = nil
	}
	defer op.cancel()
	if op.mayHaveWritten() && op.session == a.account.session {
		a.invalidateMCPLibraryWrite()
	}
	err := a.mcpLibraryError(op, result)
	if err == nil {
		switch {
		case op.scan != nil:
			result.value, err = state.deliverScan(op, result.page)
		case result.saveTarget != "":
			a.setSaved(result.saveTarget, true)
		case result.createdID != "":
			a.showPlaylist(result.createdID, op.input.Title)
		}
	}
	if err != nil {
		result.value = nil
		if errors.Is(err, errMCPLibraryUnknown) {
			a.notice = errMCPLibraryUnknown.Error()
		}
	}
	a.recordMCPAction(op.input.tool, err)
	op.result <- mcpReply{value: result.value, err: err}
}

func (a *app) mcpLibraryError(op *mcpLibraryOp, result mcpLibraryResult) error {
	var status *youtube.HTTPStatusError
	var delay mcpLibraryDelay
	state := &a.mcpLibrary
	if errors.As(result.err, &status) && status.Code == http.StatusTooManyRequests {
		state.pauseUntil = maxTime(state.pauseUntil, time.Now().Add(status.RetryAfter))
		state.reenable = state.reenable || status.RetryAfter > 5*time.Minute
	}
	if op.session == a.account.session && !a.mcpStopping() && errors.Is(result.err, youtube.ErrUnauthorized) {
		a.checkSession()
	}
	switch {
	case op.session != a.account.session || a.mcpLibraryAccess() != nil || a.mcpStopping() || op.ctx.Err() != nil:
		if op.mayHaveWritten() {
			return errMCPLibraryUnknown
		}
		if errors.Is(op.ctx.Err(), context.DeadlineExceeded) {
			return errors.New("the library request timed out")
		}
		return errMCPLibraryStale
	case status != nil && status.Code == http.StatusTooManyRequests:
		delay := mcpLibraryWait(status.RetryAfter, state.reenable)
		if result.verifyFailed {
			return fmt.Errorf("%w. %w", errMCPLibraryUnknown, delay)
		}
		return delay
	case result.verifyFailed:
		return errMCPLibraryUnknown
	case status != nil && status.Code == http.StatusUnauthorized:
		return errors.New("YouTube Music rejected the session. Check sign-in in Meiro")
	case status != nil && status.Code == http.StatusForbidden:
		return errors.New("YouTube Music denied permission. Check sign-in and collection permissions in Meiro")
	case errors.As(result.err, &delay):
		return delay
	case result.err == nil:
		return nil
	case errors.Is(result.err, youtube.ErrPrivatePlaylistOwner),
		errors.Is(result.err, youtube.ErrCollectionWriteRefused),
		errors.Is(result.err, errMCPLibraryTarget),
		errors.Is(result.err, errMCPLibraryBusy),
		errors.Is(result.err, errMCPLibraryStale):
		return result.err
	case op.mayHaveWritten():
		return errMCPLibraryUnknown
	default:
		return errors.New("could not read the collection from YouTube Music")
	}
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

type mcpLibraryCursor struct {
	tool, id, argument, kind, title string
	session                         *session
	limit, pages, rows              int
	expires                         time.Time
	busy, overflow                  bool
	items                           []any
	tokens                          []string
	seenTokens, seenIDs             map[string]bool
}

func (state *mcpLibraryState) openScan(in mcpLibraryInput, session *session, now time.Time) (*mcpLibraryCursor, error) {
	if !in.read() {
		return nil, nil
	}
	for id, scan := range state.cursors {
		if !scan.busy && !now.Before(scan.expires) {
			delete(state.cursors, id)
		}
	}
	if in.Cursor != nil {
		scan := state.cursors[*in.Cursor]
		if scan == nil || scan.session != session || scan.tool != in.tool || scan.argument != in.collectionArgument ||
			scan.kind != in.Kind || scan.limit != in.Limit {
			return nil, errMCPLibraryCursor
		}
		if scan.busy {
			return nil, errors.New("the cursor is already in use")
		}
		if scan.pages == 100 && len(scan.items) == 0 {
			delete(state.cursors, *in.Cursor)
			return nil, errMCPLibraryScanLimit
		}
		return scan, nil
	}
	if len(state.cursors) >= mcpCursorLimit {
		return nil, errors.New("too many active cursors. Finish a scan or wait for a cursor to expire")
	}
	return &mcpLibraryCursor{
		tool: in.tool, id: in.CollectionID, argument: in.collectionArgument, kind: in.Kind, limit: in.Limit, session: session,
		seenTokens: make(map[string]bool), seenIDs: make(map[string]bool),
	}, nil
}

func (scan *mcpLibraryCursor) fetch(ctx context.Context, client *youtube.Client, in mcpLibraryInput) (*youtube.BrowseResult, error) {
	if len(scan.items) != 0 {
		return nil, nil
	}
	token := ""
	if len(scan.tokens) != 0 {
		token = scan.tokens[0]
	}
	if in.tool == "library_list" {
		if token == "" {
			return client.GetLibrary(ctx)
		}
		return client.ContinueBrowse(ctx, token)
	}
	return client.CollectionTrackPage(ctx, in.CollectionID, token, mcpAlbumID.MatchString(in.CollectionID))
}

func (state *mcpLibraryState) deliverScan(op *mcpLibraryOp, page *youtube.BrowseResult) (any, error) {
	scan := op.scan
	if op.scanGeneration != state.scanGeneration {
		return nil, errMCPLibraryCursor
	}
	if op.input.Cursor == nil && len(state.cursors) >= mcpCursorLimit {
		return nil, errors.New("too many active cursors. Finish a scan or wait for a cursor to expire")
	}
	if page != nil {
		if scan.pages == 100 || scan.rows+len(page.Items) > 5000 {
			if op.input.Cursor != nil {
				delete(state.cursors, *op.input.Cursor)
			}
			return nil, errMCPLibraryScanLimit
		}
		scan.addPage(page)
		if scan.overflow {
			if op.input.Cursor != nil {
				delete(state.cursors, *op.input.Cursor)
			}
			return nil, errMCPLibraryScanLimit
		}
	}
	n := min(len(scan.items), scan.limit)
	items := append(make([]any, 0, n), scan.items[:n]...)
	scan.items = slices.Delete(scan.items, 0, n)
	more := len(scan.items) != 0 || len(scan.tokens) != 0
	reply := map[string]any{"items": items, "has_more": more}
	if scan.tool == "collection_tracks" {
		_, kind := normalizeMCPLibraryID(scan.id)
		reply["collection_id"], reply["title"], reply["kind"] = scan.id, scan.title, kind
	}
	if op.input.Cursor != nil {
		delete(state.cursors, *op.input.Cursor)
	}
	if more {
		var entropy [16]byte
		rand.Read(entropy[:])
		id := hex.EncodeToString(entropy[:])
		if state.cursors == nil {
			state.cursors = make(map[string]*mcpLibraryCursor)
		}
		scan.expires = time.Now().Add(mcpCursorTTL)
		state.cursors[id] = scan
		reply["next_cursor"] = id
	}
	return reply, nil
}

func (scan *mcpLibraryCursor) addPage(page *youtube.BrowseResult) {
	if scan.pages == 0 {
		scan.title = clipMCPText(page.Title)
	}
	scan.pages++
	scan.rows += len(page.Items)
	if len(scan.tokens) != 0 {
		scan.tokens = scan.tokens[1:]
	}
	addToken := func(token string) {
		if token == "" || scan.seenTokens[token] {
			return
		}
		if len(scan.seenTokens) == 100 {
			scan.overflow = true
			return
		}
		scan.seenTokens[token] = true
		scan.tokens = append(scan.tokens, token)
	}
	addToken(page.ContinuationToken)
	if scan.tool == "library_list" {
		for _, section := range page.Sections {
			addToken(section.ContinuationToken)
		}
	}
	for _, item := range page.Items {
		if scan.tool == "library_list" {
			id, kind := normalizeMCPLibraryID(mcpCollectionID(item))
			if kind != "" && (scan.kind == "all" || scan.kind == kind+"s") && !scan.seenIDs[id] {
				scan.seenIDs[id] = true
				scan.items = append(scan.items, map[string]string{
					"collection_id": id, "kind": kind,
					"title": clipMCPText(item.Title), "subtitle": clipMCPText(item.Subtitle),
				})
			}
		} else if mcpID.MatchString(item.VideoID) {
			scan.items = append(scan.items, map[string]string{
				"video_id": item.VideoID, "title": clipMCPText(item.Title),
				"artists": clipMCPText(shownArtist(item)), "album": clipMCPText(item.Album), "duration": clipMCPText(item.Duration),
			})
		}
	}
}

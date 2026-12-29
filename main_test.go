package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseVideoID(t *testing.T) {
	cases := map[string]string{
		"dQw4w9WgXcQ": "dQw4w9WgXcQ",
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ":          "dQw4w9WgXcQ",
		"https://youtu.be/dQw4w9WgXcQ?t=10":                    "dQw4w9WgXcQ",
		"https://www.youtube.com/shorts/dQw4w9WgXcQ":           "dQw4w9WgXcQ",
		"https://music.youtube.com/watch?v=dQw4w9WgXcQ":        "dQw4w9WgXcQ",
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ&list=PLx": "dQw4w9WgXcQ",
	}
	for in, want := range cases {
		got, err := parseVideoID(in)
		if err != nil || got != want {
			t.Errorf("parseVideoID(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := parseVideoID("https://example.com/nope"); err == nil {
		t.Error("expected error for bad url")
	}
}

func TestParsePlaylistID(t *testing.T) {
	if id, ok := parsePlaylistID("https://www.youtube.com/watch?v=dQw4w9WgXcQ&list=PLabc1234567"); !ok || id != "PLabc1234567" {
		t.Errorf("playlist from watch url: %q %v", id, ok)
	}
	if _, ok := parsePlaylistID("dQw4w9WgXcQ"); ok {
		t.Error("bare video id must not be playlist")
	}
}

func TestSanitizeFilename(t *testing.T) {
	got := sanitizeFilename(`AC/DC: "Live?" <test> | 1987`)
	if strings.ContainsAny(got, `\/:*?"<>|`) {
		t.Errorf("forbidden chars left: %q", got)
	}
	if got != "AC DC Live? test 1987" && !strings.HasPrefix(got, "AC DC") {
		t.Errorf("unexpected sanitize: %q", got)
	}
	if sanitizeFilename("...") != "untitled" {
		t.Error("dots-only must become untitled")
	}
}

func TestNormalizeAudioFormat(t *testing.T) {
	old := cfg.audioFormat
	defer func() { cfg.audioFormat = old }()
	for in, want := range map[string]string{"mp4": "m4a", "best": "orig", "ogg": "opus", "MP3": "mp3"} {
		cfg.audioFormat = in
		if err := normalizeAudioFormat(); err != nil || cfg.audioFormat != want {
			t.Errorf("%q -> %q err %v, want %q", in, cfg.audioFormat, err, want)
		}
	}
	cfg.audioFormat = "avi"
	if err := normalizeAudioFormat(); err == nil {
		t.Error("avi must be rejected")
	}
}

func TestAudioBitrateKbps(t *testing.T) {
	oldQ, oldF := cfg.audioQuality, cfg.audioFormat
	defer func() { cfg.audioQuality, cfg.audioFormat = oldQ, oldF }()
	cfg.audioFormat = "mp3"
	cfg.audioQuality = ""
	if v, _ := audioBitrateKbps(); v != 0 {
		t.Errorf("empty quality = %d, want 0 (VBR default)", v)
	}
	cfg.audioQuality = "320k"
	if v, _ := audioBitrateKbps(); v != 320 {
		t.Errorf("320k = %d", v)
	}
	cfg.audioQuality = "0"
	if v, _ := audioBitrateKbps(); v != 320 {
		t.Errorf("quality 0 mp3 = %d, want 320", v)
	}
	cfg.audioQuality = "bogus"
	if _, err := audioBitrateKbps(); err == nil {
		t.Error("bogus quality must error")
	}
}

func TestPickFormatPrefersOpus(t *testing.T) {
	old := cfg.audioFormat
	cfg.audioFormat = "opus"
	defer func() { cfg.audioFormat = old }()
	res := &resolvedTrack{Title: "x", Formats: []audioFormat{
		{ID: "140", Ext: "m4a", ACodec: "mp4a.40.2", ABRbps: 130000, AudioOnly: true},
		{ID: "251", Ext: "webm", ACodec: "opus", ABRbps: 128000, AudioOnly: true},
	}}
	f, err := pickFormat(res)
	if err != nil || f.ID != "251" {
		t.Errorf("opus target picked %q err %v, want 251", f.ID, err)
	}
}

func TestPickFormatPrefersAudioOnlyOverVideo(t *testing.T) {
	old := cfg.audioFormat
	cfg.audioFormat = "mp3"
	defer func() { cfg.audioFormat = old }()
	res := &resolvedTrack{Title: "x", Formats: []audioFormat{
		{ID: "313", Ext: "webm", ACodec: "", VCodec: "vp9", ABRbps: 13000000, AudioOnly: false},
		{ID: "140", Ext: "m4a", ACodec: "mp4a.40.2", ABRbps: 130000, AudioOnly: true},
	}}
	f, err := pickFormat(res)
	if err != nil || f.ID != "140" {
		t.Errorf("picked %q err %v, want audio-only 140", f.ID, err)
	}
}

func TestSelectPlaylistItems(t *testing.T) {
	tracks := []track{{ID: "a", Index: 1}, {ID: "b", Index: 2}, {ID: "c", Index: 3}, {ID: "d", Index: 4}, {ID: "e", Index: 5}}
	out, err := selectPlaylistItems(tracks, "2-3,5")
	if err != nil || len(out) != 3 || out[0].ID != "b" || out[2].Index != 5 {
		t.Errorf("select 2-3,5 = %v err %v", out, err)
	}
	if _, err := selectPlaylistItems(tracks, "3-1"); err == nil {
		t.Error("reversed range must error")
	}
	if _, err := selectPlaylistItems(tracks, "x"); err == nil {
		t.Error("garbage must error")
	}
}

func TestPickVideoPairUnderHeight(t *testing.T) {
	old := cfg
	defer func() { cfg = old }()
	cfg.video = true
	cfg.maxHeight = 720
	cfg.maxHeightSet = true
	cfg.mergeFormat = "auto"
	cfg.formatID = ""
	u := "https://example.invalid/stream"
	res := &resolvedTrack{Title: "x", Formats: []audioFormat{
		{ID: "137", URL: u, Ext: "mp4", VCodec: "avc1.640028", Height: 1080, FPS: 30, AudioOnly: false},
		{ID: "248", URL: u, Ext: "webm", VCodec: "vp9", Height: 1080, FPS: 30, AudioOnly: false},
		{ID: "136", URL: u, Ext: "mp4", VCodec: "avc1.4d401f", Height: 720, FPS: 30, AudioOnly: false},
		{ID: "140", URL: u, Ext: "m4a", ACodec: "mp4a.40.2", ABRbps: 130000, AudioOnly: true},
		{ID: "251", URL: u, Ext: "webm", ACodec: "opus", ABRbps: 128000, AudioOnly: true},
	}}
	pairs, err := pickVideoPairs(res)
	if err != nil || len(pairs) == 0 {
		t.Fatalf("pickVideoPairs: %v", err)
	}
	p := pairs[0]
	if p.Video.ID != "136" || p.Audio.ID != "140" || p.Container != "mp4" {
		t.Errorf("pair = video %s + audio %s in %s, want 136+140 mp4", p.Video.ID, p.Audio.ID, p.Container)
	}

	cfg.formatID = "140"
	if _, err := pickVideoPairs(res); err == nil {
		t.Error("audio-only format id with --video must error")
	}
}

func TestParseVideoFlags(t *testing.T) {
	old := cfg
	defer func() { cfg = old }()
	inputs, _, err := parseArgs([]string{"--video", "--max-height", "720", "--merge-format", "mkv", "dQw4w9WgXcQ"})
	if err != nil || len(inputs) != 1 || !cfg.video || cfg.maxHeight != 720 || cfg.mergeFormat != "mkv" {
		t.Errorf("video flags: inputs=%v video=%v maxH=%d merge=%q err=%v", inputs, cfg.video, cfg.maxHeight, cfg.mergeFormat, err)
	}
	cfg = config{audioFormat: "mp3", embedMetadata: true}
	if _, _, err := parseArgs([]string{"--audio-format", "orig", "dQw4w9WgXcQ"}); err != nil || !cfg.audioFormatSet {
		t.Errorf("audio-format flag must mark explicit choice: err=%v err=%v", cfg.audioFormatSet, err)
	}
}

func TestResolveMissingArgsNonTTY(t *testing.T) {
	if stdinIsTTY() {
		t.Skip("stdin is a TTY in this test environment")
	}
	old := cfg
	defer func() { cfg = old }()
	cfg = config{audioFormat: "mp3", embedMetadata: true}
	if err := resolveMissingArgs(); err == nil {
		t.Error("no type argument and no TTY must be a missing-argument error")
	}
	cfg.video = true
	cfg.audioFormatSet = false
	if err := resolveMissingArgs(); err == nil {
		t.Error("--video without --max-height and no TTY must error")
	}
}

func TestResolveNativeRetriesWithVisitorData(t *testing.T) {
	var sawVDInBody, sawVDInHeader bool
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		var body struct {
			Context struct {
				Client struct {
					VisitorData string `json:"visitorData"`
				} `json:"client"`
			} `json:"context"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		if body.Context.Client.VisitorData == "" {
			// LOGIN_REQUIRED, but the response still carries a visitorData.
			_, _ = w.Write([]byte(`{"responseContext":{"visitorData":"VD123"},"playabilityStatus":{"status":"LOGIN_REQUIRED","reason":"Sign in to confirm you're not a bot"}}`))
			return
		}
		sawVDInBody = body.Context.Client.VisitorData == "VD123"
		sawVDInHeader = r.Header.Get("X-Goog-Visitor-Id") == "VD123"
		_, _ = w.Write([]byte(`{"responseContext":{"visitorData":"VD123"},"playabilityStatus":{"status":"OK"},"videoDetails":{"videoId":"x","title":"T","lengthSeconds":"100"},"streamingData":{"adaptiveFormats":[{"itag":140,"url":"https://example.invalid/a","mimeType":"audio/mp4; codecs=\"mp4a.40.2\"","bitrate":130000,"contentLength":"1234"}]}}`))
	}))
	defer srv.Close()

	oldURLs, oldCfg := innertubePlayerURLs, cfg
	defer func() { innertubePlayerURLs, cfg = oldURLs, oldCfg }()
	innertubePlayerURLs = []string{srv.URL}
	cfg = config{audioFormat: "mp3", embedMetadata: true}

	res, err := resolveNative("x")
	if err != nil {
		t.Fatalf("resolveNative: %v", err)
	}
	if res.Source != "native" || len(res.Formats) != 1 || res.Formats[0].ID != "140" {
		t.Errorf("unexpected resolve: %+v formats=%+v", res, res.Formats)
	}
	if requests != 2 || !sawVDInBody || !sawVDInHeader {
		t.Errorf("requests=%d vdInBody=%v vdInHeader=%v, want 2/true/true", requests, sawVDInBody, sawVDInHeader)
	}
}

func TestParsePlaylistPageSingleColumn(t *testing.T) {
	raw := []byte(`{"contents":{"singleColumnBrowseResultsRenderer":{"tabs":[{"tabRenderer":{"content":{"sectionListRenderer":{"contents":[{"playlistVideoListRenderer":{"contents":[{"playlistVideoRenderer":{"videoId":"abc12345678","title":{"runs":[{"text":"One"}]}}},{"playlistVideoRenderer":{"videoId":"defgh567890","title":{"runs":[{"text":"Two"}]}}},{"continuationItemRenderer":{"continuationEndpoint":{"continuationCommand":{"token":"TOK1"}}}}]}}]}}}}]}}}`)
	videos, next := parsePlaylistPage(raw)
	if len(videos) != 2 || videos[0].PlaylistVideoRenderer.VideoID != "abc12345678" || videos[1].PlaylistVideoRenderer.VideoID != "defgh567890" {
		t.Errorf("videos = %+v, want the 2 fixture entries in order", videos)
	}
	if next != "TOK1" {
		t.Errorf("next = %q, want TOK1", next)
	}
}

func TestDumpPlaylistJSON(t *testing.T) {
	b, err := dumpPlaylistJSON([]track{
		{ID: "abc12345678", Title: "One", Duration: 61},
		{ID: "defgh567890", Title: "Two"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"id":"abc12345678","title":"One","duration":61},{"id":"defgh567890","title":"Two"}]`
	if string(b) != want {
		t.Errorf("dump = %s, want %s", b, want)
	}
}

func TestExpandTemplateAndOutputPath(t *testing.T) {
	oldOut, oldDir := cfg.output, cfg.outDir
	defer func() { cfg.output, cfg.outDir = oldOut, oldDir }()
	res := &resolvedTrack{ID: "dQw4w9WgXcQ", Title: "A/B Test", Author: "Some One", Duration: 213}
	got := expandTemplate("%(playlist_index)03d - %(title)s.%(ext)s", res, "mp3", 7)
	if got != "007 - A B Test.mp3" {
		t.Errorf("template = %q", got)
	}

	cfg.output = ""
	cfg.outDir = t.TempDir()
	p, err := outputPath(res, audioFormat{Ext: "webm"}, "mp3", 0)
	if err != nil || filepath.Dir(p) != cfg.outDir || !strings.HasSuffix(p, ".mp3") {
		t.Errorf("default path = %q err %v", p, err)
	}

	cfg.output = filepath.Join(t.TempDir(), "custom")
	p, _ = outputPath(res, audioFormat{}, "opus", 0)
	if !strings.HasSuffix(p, ".opus") {
		t.Errorf("plain -o must gain target ext: %q", p)
	}
	if _, err := os.Stat(cfg.outDir); err != nil {
		t.Error(err)
	}
}

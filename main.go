package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const version = "0.3.1"

type config struct {
	resolver       string // auto|native|ytdlp
	play           bool
	audioFormat    string // mp3|m4a|opus|flac|wav|orig
	audioFormatSet bool
	audioQuality   string
	video          bool
	maxHeight      int
	maxHeightSet   bool
	mergeFormat    string // auto|mp4|mkv|webm
	formatID       string
	output         string
	outDir         string
	noPlaylist     bool
	playlistItems  string
	overwrite      bool
	embedThumb     bool
	embedMetadata  bool
	listFormats    bool
	getURL         bool
	dumpJSON       bool
	simulate       bool
	showVersion    bool
}

var cfg = config{resolver: "auto", audioFormat: "mp3", embedMetadata: true}

var stats struct {
	done    int
	skipped int
	failed  int
}

var errSkipped = errors.New("skipped")

// --- Innertube (native extractor) raw types ---

type innertubeFormat struct {
	Itag            int    `json:"itag"`
	URL             string `json:"url"`
	SignatureCipher string `json:"signatureCipher"`
	MimeType        string `json:"mimeType"`
	Bitrate         int    `json:"bitrate"`
	AverageBitrate  int    `json:"averageBitrate"`
	ContentLength   string `json:"contentLength"`
	AudioQuality    string `json:"audioQuality"`
	QualityLabel    string `json:"qualityLabel"`
	Width           int    `json:"width"`
	Height          int    `json:"height"`
	FPS             int    `json:"fps"`
}

type playerResponse struct {
	ResponseContext struct {
		VisitorData string `json:"visitorData"`
	} `json:"responseContext"`
	PlayabilityStatus struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	} `json:"playabilityStatus"`
	VideoDetails struct {
		VideoID       string `json:"videoId"`
		Title         string `json:"title"`
		Author        string `json:"author"`
		LengthSeconds string `json:"lengthSeconds"`
		Thumbnail     struct {
			Thumbnails []struct {
				URL string `json:"url"`
			} `json:"thumbnails"`
		} `json:"thumbnail"`
	} `json:"videoDetails"`
	StreamingData struct {
		Formats         []innertubeFormat `json:"formats"`
		AdaptiveFormats []innertubeFormat `json:"adaptiveFormats"`
	} `json:"streamingData"`
}

type browseResponse struct {
	Contents struct {
		TwoColumnBrowseResultsRenderer struct {
			Tabs []struct {
				TabRenderer struct {
					Content struct {
						SectionListRenderer struct {
							Contents []struct {
								ItemSectionRenderer struct {
									Contents []struct {
										PlaylistVideoListRenderer struct {
											Contents []playlistItem `json:"contents"`
										} `json:"playlistVideoListRenderer"`
									} `json:"contents"`
								} `json:"itemSectionRenderer"`
							} `json:"contents"`
						} `json:"sectionListRenderer"`
					} `json:"content"`
				} `json:"tabRenderer"`
			} `json:"tabs"`
		} `json:"twoColumnBrowseResultsRenderer"`
	} `json:"contents"`
	OnResponseReceivedActions []struct {
		AppendContinuationItemsAction struct {
			ContinuationItems []playlistItem `json:"continuationItems"`
		} `json:"appendContinuationItemsAction"`
	} `json:"onResponseReceivedActions"`
}

type playlistItem struct {
	PlaylistVideoRenderer struct {
		VideoID string `json:"videoId"`
		Title   struct {
			Runs []struct {
				Text string `json:"text"`
			} `json:"runs"`
		} `json:"title"`
	} `json:"playlistVideoRenderer"`
	ContinuationItemRenderer struct {
		ContinuationEndpoint struct {
			ContinuationCommand struct {
				Token string `json:"token"`
			} `json:"continuationCommand"`
		} `json:"continuationEndpoint"`
	} `json:"continuationItemRenderer"`
}

type track struct {
	ID    string
	Title string
	Index int // 1-based position in playlist, 0 if unknown
}

// --- Normalized resolved track ---

type audioFormat struct {
	ID        string `json:"format_id"`
	URL       string `json:"url"`
	Ext       string `json:"ext"`
	Mime      string `json:"mime_type,omitempty"`
	ACodec    string `json:"acodec,omitempty"`
	VCodec    string `json:"vcodec,omitempty"`
	ABRbps    int64  `json:"abr_bps,omitempty"`
	Size      int64  `json:"filesize,omitempty"`
	Width     int    `json:"width,omitempty"`
	Height    int    `json:"height,omitempty"`
	FPS       int    `json:"fps,omitempty"`
	AudioOnly bool   `json:"audio_only,omitempty"`
}

type resolvedTrack struct {
	ID       string        `json:"id"`
	Title    string        `json:"title"`
	Author   string        `json:"author,omitempty"`
	Duration int           `json:"duration,omitempty"`
	ThumbURL string        `json:"thumbnail,omitempty"`
	Source   string        `json:"source,omitempty"`
	Visionos bool          `json:"-"`
	Formats  []audioFormat `json:"formats"`
}

var httpClient = &http.Client{Timeout: 20 * time.Second}

func main() {
	inputs, help, err := parseArgs(os.Args[1:])
	if help {
		printUsage()
		return
	}
	if cfg.showVersion {
		fmt.Println("ytdlp-go " + version)
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(2)
	}
	if err := normalizeAudioFormat(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(2)
	}
	if _, err := audioBitrateKbps(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(2)
	}
	if err := normalizeMergeFormat(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(2)
	}
	if cfg.video && cfg.audioFormatSet {
		fmt.Fprintln(os.Stderr, "error: --video conflicts with --audio-format (pick --video for video, --audio-format for audio)")
		os.Exit(2)
	}
	if cfg.play && cfg.video {
		fmt.Fprintln(os.Stderr, "error: --play is audio playback and conflicts with --video")
		os.Exit(2)
	}
	if err := resolveMissingArgs(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(2)
	}

	if len(inputs) == 0 {
		fmt.Println("ytdlp-go: paste YouTube URL/video ID/playlist URL (one per line). Ctrl+D to exit.")
		for {
			fmt.Print("> ")
			line, err := readStdinLine()
			if err != nil {
				fmt.Println()
				break
			}
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if err := handleInput(line); err != nil {
				stats.failed++
				fmt.Fprintln(os.Stderr, "error:", err)
			}
		}
	} else {
		for _, a := range inputs {
			if err := handleInput(a); err != nil {
				stats.failed++
				fmt.Fprintln(os.Stderr, "error:", err)
			}
		}
	}

	if total := stats.done + stats.skipped + stats.failed; total > 0 {
		// stderr: keep stdout clean for -g/-j scripting
		fmt.Fprintf(os.Stderr, "done: %d ok, %d skipped, %d failed\n", stats.done, stats.skipped, stats.failed)
	}
	if stats.failed > 0 {
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println("ytdlp-go - lightweight YouTube downloader in Go: audio or video (own yt-dlp, small)")
	fmt.Println("usage: ytdlp-go [options] <url|video-id|playlist> ...")
	fmt.Println("")
	fmt.Println("A download type is required: pass --audio-format or --video (with")
	fmt.Println("--max-height), or run in a terminal and you will be asked to choose")
	fmt.Println("type/quality. In scripts (stdin not a TTY) a missing type/quality")
	fmt.Println("argument is an error, exit code 2 - nothing is guessed.")
	fmt.Println("")
	fmt.Println("audio download: best audio stream -> file, converted with ffmpeg")
	fmt.Println("  -x, --extract-audio        audio download, mp3 unless --audio-format given")
	fmt.Println("  --audio-format FORMAT      mp3|m4a|opus|flac|wav|orig")
	fmt.Println("                               orig = keep source stream as-is, no re-encode")
	fmt.Println("  --audio-quality Q          0-10 (0=best) or bitrate, e.g. 320k, 128k")
	fmt.Println("")
	fmt.Println("video download: bestvideo + bestaudio, merged by ffmpeg (stream copy)")
	fmt.Println("      --video                download video (merged, not re-encoded by default)")
	fmt.Println("      --max-height N         max video height in pixels, e.g. 720, 1080 (implies --video)")
	fmt.Println("      --merge-format FMT     auto|mp4|mkv|webm (default auto, by codecs)")
	fmt.Println("  -f, --format ID            pick format id (e.g. 251, 140, 137) or bestaudio")
	fmt.Println("  -o, --output TEMPLATE      output template: %(title)s.%(ext)s, %(id)s, %(uploader)s,")
	fmt.Println("                               %(duration)s, %(playlist_index)s")
	fmt.Println("  -P, --paths DIR            output directory (default ~/Music)")
	fmt.Println("      --overwrite            overwrite existing files (default: skip)")
	fmt.Println("      --embed-thumbnail      embed cover art (mp3/m4a/flac)")
	fmt.Println("      --no-embed-metadata    do not write title/artist tags")
	fmt.Println("      --no-playlist          single video even if URL has list=...")
	fmt.Println("      --playlist-items RANGE items to take, e.g. 1-3,5,7-9")
	fmt.Println("")
	fmt.Println("other modes:")
	fmt.Println("      --play                 play audio via mpv instead of downloading")
	fmt.Println("  -F, --list-formats         list formats and exit")
	fmt.Println("  -g, --get-url              print stream URL(s) only (video mode: video + audio)")
	fmt.Println("  -j, --dump-json            print track metadata as JSON")
	fmt.Println("  -s, --simulate             show what would be downloaded")
	fmt.Println("")
	fmt.Println("resolver:")
	fmt.Println("      --auto                 native Innertube first, yt-dlp fallback (default)")
	fmt.Println("      --native-only          built-in extractor only (no yt-dlp)")
	fmt.Println("      --ytdlp-only           resolve via yt-dlp binary")
	fmt.Println("")
	fmt.Println("No args: interactive mode (paste links, one per line).")
	fmt.Println("Examples:")
	fmt.Println("  ytdlp-go --audio-format mp3 https://www.youtube.com/watch?v=dQw4w9WgXcQ")
	fmt.Println("  ytdlp-go --audio-format opus --audio-quality 160k <url>")
	fmt.Println("  ytdlp-go --audio-format orig -P ~/Music/rock <playlist-url>")
	fmt.Println("  ytdlp-go --video --max-height 720 <url>")
	fmt.Println("  ytdlp-go --play <url>")
}

func parseArgs(args []string) (inputs []string, help bool, err error) {
	needValue := func(i *int, name, inline string, hasInline bool) (string, error) {
		if hasInline {
			return inline, nil
		}
		if *i+1 >= len(args) {
			return "", fmt.Errorf("flag %s needs a value", name)
		}
		*i++
		return args[*i], nil
	}

	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			inputs = append(inputs, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "--") {
			name, inline, hasInline := a, "", false
			if eq := strings.Index(a, "="); eq >= 0 {
				name, inline, hasInline = a[:eq], a[eq+1:], true
			}
			switch name {
			case "--help":
				help = true
			case "--version":
				cfg.showVersion = true
			case "--auto":
				cfg.resolver = "auto"
			case "--native-only":
				cfg.resolver = "native"
			case "--ytdlp-only":
				cfg.resolver = "ytdlp"
			case "--play":
				cfg.play = true
			case "--video":
				cfg.video = true
			case "--extract-audio":
				// accepted for yt-dlp compatibility; audio is explicit via --audio-format
				cfg.audioFormatSet = true
			case "--no-extract":
				cfg.audioFormat = "orig"
				cfg.audioFormatSet = true
			case "--audio-format":
				v, e := needValue(&i, name, inline, hasInline)
				if e != nil {
					return nil, false, e
				}
				cfg.audioFormat = v
				cfg.audioFormatSet = true
			case "--max-height":
				v, e := needValue(&i, name, inline, hasInline)
				if e != nil {
					return nil, false, e
				}
				n, aerr := strconv.Atoi(v)
				if aerr != nil || n <= 0 {
					return nil, false, fmt.Errorf("bad --max-height %q (want pixels, e.g. 720)", v)
				}
				cfg.maxHeight = n
				cfg.maxHeightSet = true
				cfg.video = true
			case "--merge-format", "--merge-output-format":
				v, e := needValue(&i, name, inline, hasInline)
				if e != nil {
					return nil, false, e
				}
				cfg.mergeFormat = v
				cfg.video = true
			case "--audio-quality":
				v, e := needValue(&i, name, inline, hasInline)
				if e != nil {
					return nil, false, e
				}
				cfg.audioQuality = v
			case "--format":
				v, e := needValue(&i, name, inline, hasInline)
				if e != nil {
					return nil, false, e
				}
				cfg.formatID = normalizeFormatID(v)
			case "--output":
				v, e := needValue(&i, name, inline, hasInline)
				if e != nil {
					return nil, false, e
				}
				cfg.output = v
			case "--paths":
				v, e := needValue(&i, name, inline, hasInline)
				if e != nil {
					return nil, false, e
				}
				cfg.outDir = v
			case "--playlist-items":
				v, e := needValue(&i, name, inline, hasInline)
				if e != nil {
					return nil, false, e
				}
				cfg.playlistItems = v
			case "--no-playlist":
				cfg.noPlaylist = true
			case "--yes-playlist":
				cfg.noPlaylist = false
			case "--overwrite":
				cfg.overwrite = true
			case "--no-overwrite":
				cfg.overwrite = false
			case "--embed-thumbnail":
				cfg.embedThumb = true
			case "--no-embed-thumbnail":
				cfg.embedThumb = false
			case "--embed-metadata":
				cfg.embedMetadata = true
			case "--no-embed-metadata":
				cfg.embedMetadata = false
			case "--list-formats":
				cfg.listFormats = true
			case "--get-url":
				cfg.getURL = true
			case "--dump-json":
				cfg.dumpJSON = true
			case "--simulate":
				cfg.simulate = true
			default:
				return nil, false, fmt.Errorf("unknown flag: %s", name)
			}
			continue
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			short := a[1:]
			for j := 0; j < len(short); j++ {
				switch short[j] {
				case 'h':
					help = true
				case 'V':
					cfg.showVersion = true
				case 'x':
					// extract audio (default)
				case 'F':
					cfg.listFormats = true
				case 'g':
					cfg.getURL = true
				case 'j':
					cfg.dumpJSON = true
				case 's':
					cfg.simulate = true
				case 'o', 'P', 'f':
					rest := short[j+1:]
					var v string
					if rest != "" {
						v = strings.TrimPrefix(rest, "=")
					} else {
						vv, e := needValue(&i, "-"+string(short[j]), "", false)
						if e != nil {
							return nil, false, e
						}
						v = vv
					}
					switch short[j] {
					case 'o':
						cfg.output = v
					case 'P':
						cfg.outDir = v
					case 'f':
						cfg.formatID = normalizeFormatID(v)
					}
					j = len(short) // value consumed rest/next arg
				default:
					return nil, false, fmt.Errorf("unknown flag: -%c", short[j])
				}
			}
			continue
		}
		inputs = append(inputs, a)
	}
	return inputs, help, nil
}

func normalizeFormatID(v string) string {
	v = strings.TrimSpace(v)
	if idx := strings.Index(v, "/"); idx >= 0 {
		v = v[:idx]
	}
	switch v {
	case "", "bestaudio", "best", "bestaudio/best":
		return ""
	}
	return v
}

func normalizeAudioFormat() error {
	switch strings.ToLower(strings.TrimSpace(cfg.audioFormat)) {
	case "", "mp3":
		cfg.audioFormat = "mp3"
	case "m4a", "mp4":
		cfg.audioFormat = "m4a"
	case "opus", "ogg":
		cfg.audioFormat = "opus"
	case "flac":
		cfg.audioFormat = "flac"
	case "wav", "wave":
		cfg.audioFormat = "wav"
	case "orig", "original", "best":
		cfg.audioFormat = "orig"
	default:
		return fmt.Errorf("bad --audio-format %q (want mp3|m4a|opus|flac|wav|orig)", cfg.audioFormat)
	}
	return nil
}

func normalizeMergeFormat() error {
	switch strings.ToLower(strings.TrimSpace(cfg.mergeFormat)) {
	case "":
		cfg.mergeFormat = "auto"
	case "auto", "mp4", "mkv", "webm":
		cfg.mergeFormat = strings.ToLower(strings.TrimSpace(cfg.mergeFormat))
	default:
		return fmt.Errorf("bad --merge-format %q (want auto|mp4|mkv|webm)", cfg.mergeFormat)
	}
	return nil
}

// audioBitrateKbps returns 0 for "use codec default/VBR".
func audioBitrateKbps() (int, error) {
	q := strings.TrimSpace(cfg.audioQuality)
	if q == "" {
		return 0, nil
	}
	if strings.HasSuffix(q, "k") || strings.HasSuffix(q, "K") {
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSuffix(q, "k"), "K"))
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("bad --audio-quality %q", cfg.audioQuality)
		}
		return n, nil
	}
	f, err := strconv.ParseFloat(q, 64)
	if err != nil || f < 0 {
		return 0, fmt.Errorf("bad --audio-quality %q (want 0-10 or e.g. 320k)", cfg.audioQuality)
	}
	if f > 10 {
		return int(f), nil // treat as kbps, e.g. 320
	}
	tables := map[string][]int{
		"mp3":  {320, 280, 256, 224, 192, 160, 128, 112, 96, 64, 48},
		"m4a":  {256, 224, 192, 176, 160, 128, 112, 96, 80, 64, 48},
		"opus": {256, 224, 192, 176, 160, 128, 112, 96, 80, 64, 48},
	}
	t, ok := tables[cfg.audioFormat]
	if !ok {
		return 0, nil // lossless formats ignore quality
	}
	return t[int(f)], nil
}

// resolveMissingArgs enforces explicit type/quality arguments for
// downloads. Without them: prompt in a terminal, refuse in scripts
// (stdin is not a TTY) with a missing-argument error instead of guessing.
func resolveMissingArgs() error {
	if cfg.listFormats || cfg.getURL || cfg.dumpJSON || cfg.simulate || cfg.play {
		return nil
	}
	needType := !cfg.video && !cfg.audioFormatSet
	needHeight := cfg.video && !cfg.maxHeightSet
	if !needType && !needHeight {
		return nil
	}
	if !stdinIsTTY() {
		if needType {
			return errors.New("missing required argument: --audio-format or --video (pass e.g. --audio-format mp3, --audio-format orig, or --video --max-height 720)")
		}
		return errors.New("missing required argument: --max-height (pass e.g. --video --max-height 720)")
	}

	if needType {
		choice, err := promptChoice("Select download type:", []string{"audio", "video"}, 1)
		if err != nil {
			return err
		}
		if choice == 2 {
			cfg.video = true
			needHeight = true
		} else {
			cfg.audioFormatSet = true
			// cfg.audioFormat still holds the default (mp3) unless the user set it.
			fchoice, err := promptChoice("Select audio format:", []string{"mp3", "orig (source stream as-is)", "m4a", "opus", "flac", "wav"}, 1)
			if err != nil {
				return err
			}
			switch fchoice {
			case 2:
				cfg.audioFormat = "orig"
			case 3:
				cfg.audioFormat = "m4a"
			case 4:
				cfg.audioFormat = "opus"
			case 5:
				cfg.audioFormat = "flac"
			case 6:
				cfg.audioFormat = "wav"
			default:
				cfg.audioFormat = "mp3"
			}
			if err := normalizeAudioFormat(); err != nil {
				return err
			}
			if cfg.audioQuality == "" && (cfg.audioFormat == "mp3" || cfg.audioFormat == "m4a" || cfg.audioFormat == "opus") {
				qchoice, err := promptChoice("Select audio quality:", []string{"default", "best (0)", "320k", "192k", "128k"}, 1)
				if err != nil {
					return err
				}
				switch qchoice {
				case 2:
					cfg.audioQuality = "0"
				case 3:
					cfg.audioQuality = "320k"
				case 4:
					cfg.audioQuality = "192k"
				case 5:
					cfg.audioQuality = "128k"
				}
			}
		}
	}
	if needHeight && cfg.video && !cfg.maxHeightSet {
		hchoice, err := promptChoice("Select video quality (max height):", []string{"1080p", "2160p (4K)", "720p", "480p", "360p"}, 1)
		if err != nil {
			return err
		}
		switch hchoice {
		case 2:
			cfg.maxHeight = 2160
		case 3:
			cfg.maxHeight = 720
		case 4:
			cfg.maxHeight = 480
		case 5:
			cfg.maxHeight = 360
		default:
			cfg.maxHeight = 1080
		}
		cfg.maxHeightSet = true
	}
	return nil
}

func stdinIsTTY() bool {
	st, err := os.Stdin.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	// /dev/null is also a char device; do not treat it as a terminal.
	if dst, err := os.Stat(os.DevNull); err == nil {
		if s1, ok := st.Sys().(*syscall.Stat_t); ok {
			if s2, ok := dst.Sys().(*syscall.Stat_t); ok && s1.Dev == s2.Dev && s1.Ino == s2.Ino {
				return false
			}
		}
	}
	return true
}

// readStdinLine reads one line byte-by-byte (no buffering past the newline,
// so prompts and the interactive loop can share stdin safely).
func readStdinLine() (string, error) {
	var buf []byte
	var one [1]byte
	for {
		n, err := os.Stdin.Read(one[:])
		if n > 0 {
			if one[0] == '\n' {
				return strings.TrimRight(string(buf), "\r\n"), nil
			}
			buf = append(buf, one[0])
		}
		if err != nil {
			if len(buf) > 0 {
				return strings.TrimRight(string(buf), "\r\n"), nil
			}
			return "", err
		}
		if n == 0 {
			return strings.TrimRight(string(buf), "\r\n"), nil
		}
	}
}

// promptChoice prints a numbered menu (1-based) and returns the choice.
// Empty input selects def. Understands numbers and the option keywords.
func promptChoice(title string, options []string, def int) (int, error) {
	fmt.Println(title)
	for i, opt := range options {
		fmt.Printf("  %d) %s\n", i+1, opt)
	}
	for attempt := 0; attempt < 5; attempt++ {
		fmt.Printf("Choice [%d]: ", def)
		line, err := readStdinLine()
		if err != nil {
			return 0, errors.New("missing required argument: no input given (pass the flag explicitly, e.g. --audio-format mp3 or --video --max-height 720)")
		}
		line = strings.TrimSpace(strings.ToLower(line))
		if line == "" {
			return def, nil
		}
		if n, aerr := strconv.Atoi(line); aerr == nil && n >= 1 && n <= len(options) {
			return n, nil
		}
		for i, opt := range options {
			key := strings.Fields(strings.ToLower(opt))
			if len(key) > 0 && (line == key[0] || strings.HasPrefix(line, key[0])) {
				return i + 1, nil
			}
		}
		fmt.Fprintf(os.Stderr, "invalid choice %q, try again\n", line)
	}
	return def, nil
}

func handleInput(input string) error {
	if pid, ok := parsePlaylistID(input); ok && !cfg.noPlaylist {
		fmt.Println("[playlist]", pid)
		tracks, err := extractPlaylist(pid)
		if err != nil {
			return err
		}
		for i := range tracks {
			tracks[i].Index = i + 1
		}
		if cfg.playlistItems != "" {
			tracks, err = selectPlaylistItems(tracks, cfg.playlistItems)
			if err != nil {
				return err
			}
		}
		if len(tracks) == 0 {
			return errors.New("no tracks found in playlist")
		}
		fmt.Printf("found %d tracks\n", len(tracks))
		for i, tr := range tracks {
			idx := tr.Index
			if idx == 0 {
				idx = i + 1
			}
			fmt.Printf("\n[%d/%d] %s (%s)\n", i+1, len(tracks), tr.Title, tr.ID)
			if err := handleVideo(tr.ID, tr.Title, idx); err != nil {
				stats.failed++
				fmt.Fprintln(os.Stderr, "  skip:", err)
			}
		}
		return nil
	}
	id, err := parseVideoID(input)
	if err != nil {
		return err
	}
	return handleVideo(id, "", 0)
}

func handleVideo(id, fallbackTitle string, playlistIndex int) error {
	res, err := resolveTrack(id)
	if err != nil {
		return err
	}
	if res.Title == "" {
		res.Title = fallbackTitle
	}
	if res.Title == "" {
		res.Title = id
	}
	err = processResolved(res, playlistIndex)
	if err == nil || cfg.play || !strings.Contains(err.Error(), "403") {
		return err
	}
	// Download got 403 (format family not downloadable without a token):
	// re-resolve through the other source once and retry.
	var res2 *resolvedTrack
	var err2 error
	switch {
	case cfg.resolver == "auto" && res.Source == "native":
		fmt.Fprintln(os.Stderr, "native download 403, fallback: trying yt-dlp...")
		res2, err2 = resolveWithYtDlp(id)
	case res.Source == "yt-dlp" && res.Visionos && cfg.resolver != "native":
		fmt.Fprintln(os.Stderr, "yt-dlp/visionos download 403, retrying with default yt-dlp clients...")
		res2, err2 = resolveYtDlpPlain(id)
	}
	if err2 != nil || res2 == nil {
		return err
	}
	if res2.Title == "" {
		res2.Title = res.Title
	}
	return processResolved(res2, playlistIndex)
}

func processResolved(res *resolvedTrack, playlistIndex int) error {
	var picked audioFormat
	if !cfg.video {
		var err error
		picked, err = pickFormat(res)
		if err != nil && !cfg.dumpJSON {
			return err
		}
	}

	switch {
	case cfg.listFormats:
		printFormats(res)
		stats.done++
		return nil
	case cfg.dumpJSON:
		b, _ := json.MarshalIndent(res, "", "  ")
		fmt.Println(string(b))
		stats.done++
		return nil
	case cfg.getURL:
		if cfg.video {
			pairs, err := pickVideoPairs(res)
			if err != nil {
				return err
			}
			fmt.Println(pairs[0].Video.URL)
			if !pairs[0].Combined {
				fmt.Println(pairs[0].Audio.URL)
			}
		} else {
			fmt.Println(picked.URL)
		}
		stats.done++
		return nil
	case cfg.simulate:
		if cfg.video {
			pairs, err := pickVideoPairs(res)
			if err != nil {
				return err
			}
			p := pairs[0]
			fmt.Printf("title:     %s\nvideo:     %s (%s, %s, %dp%d)\naudio:     %s (%s, %s, %dkbps)\ncontainer: %s\n", res.Title, p.Video.ID, p.Video.Ext, p.Video.VCodec, p.Video.Height, p.Video.FPS, p.Audio.ID, p.Audio.Ext, p.Audio.ACodec, p.Audio.ABRbps/1000, p.Container)
		} else {
			fmt.Printf("title:  %s\nformat: %s (%s, %s, %dkbps)\nurl:    %s\n", res.Title, picked.ID, picked.Ext, picked.ACodec, picked.ABRbps/1000, truncate(picked.URL, 100))
		}
		stats.done++
		return nil
	case cfg.play:
		fmt.Println("title:", res.Title)
		fmt.Println("source:", res.Source)
		fmt.Println("stream:", truncate(picked.URL, 120))
		if err := playStream(picked.URL, res.Title); err != nil {
			return err
		}
		stats.done++
		return nil
	}

	if cfg.video {
		pairs, err := pickVideoPairs(res)
		if err != nil {
			return err
		}
		var lastErr error
		for i, pair := range pairs {
			if i >= 3 {
				break
			}
			err := downloadVideoPair(res, pair, playlistIndex)
			if err == nil {
				stats.done++
				return nil
			}
			if errors.Is(err, errSkipped) {
				stats.skipped++
				return nil
			}
			lastErr = err
			if !strings.Contains(err.Error(), "403") {
				return err
			}
			fmt.Fprintf(os.Stderr, "video format %s: 403, trying next...\n", pair.Video.ID)
			if p, perr := outputPath(res, pair.Video, pair.Container, playlistIndex); perr == nil {
				os.Remove(p + ".part")
				os.Remove(p + ".tmp." + pair.Container)
				os.Remove(p + ".video." + pair.Video.Ext + ".part")
				os.Remove(p + ".audio." + pair.Audio.Ext + ".part")
			}
		}
		return lastErr
	}

	// Try the picked format first; on 403 walk to the next candidates
	// (different client families behind the same itag often differ in
	// whether the CDN will actually serve the file).
	cands := []audioFormat{picked}
	if cfg.formatID == "" {
		cands = sortedFormats(res.Formats)
	}
	var lastErr error
	for i, f := range cands {
		if i >= 3 {
			break
		}
		err := downloadTrack(res, f, playlistIndex)
		if err == nil {
			stats.done++
			return nil
		}
		if errors.Is(err, errSkipped) {
			stats.skipped++
			return nil
		}
		lastErr = err
		if !strings.Contains(err.Error(), "403") {
			return err
		}
		fmt.Fprintf(os.Stderr, "format %s: 403, trying next...\n", f.ID)
		if p, perr := outputPath(res, f, targetExtFor(f), playlistIndex); perr == nil {
			os.Remove(p + ".part")
			os.Remove(p + ".tmp." + targetExtFor(f))
		}
	}
	return lastErr
}

// --- Resolvers ---

func resolveTrack(id string) (*resolvedTrack, error) {
	switch cfg.resolver {
	case "ytdlp":
		return resolveWithYtDlp(id)
	case "native":
		return resolveNative(id)
	default: // auto
		res, err := resolveNative(id)
		if err == nil {
			return res, nil
		}
		fmt.Fprintln(os.Stderr, "native extract failed:", err)
		fmt.Fprintln(os.Stderr, "fallback: trying yt-dlp...")
		return resolveWithYtDlp(id)
	}
}

func resolveNative(id string) (*resolvedTrack, error) {
	// VISIONOS first: returns direct (no signatureCipher) audio URLs, and
	// bounded-range downloads from them run at full speed. ANDROID_VR URLs
	// stop with 403 after the first 1 MiB, plain GETs get throttled to a
	// crawl - both verified against googlevideo, hence this order.
	clients := []struct {
		client map[string]any
		ua     string
	}{
		{map[string]any{"clientName": "VISIONOS", "clientVersion": "1.02", "deviceMake": "Apple", "deviceModel": "RealityDevice17,1", "osName": "visionOS", "osVersion": "26.5.23O471", "hl": "en", "gl": "US"},
			"Mozilla/5.0 (Macintosh; Intel Mac OS X 15_7_3) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Safari/605.1.15"},
		{map[string]any{"clientName": "ANDROID_VR", "clientVersion": "1.65.10", "deviceMake": "Oculus", "deviceModel": "Quest 3", "osName": "Android", "osVersion": "12L", "hl": "en", "gl": "US"},
			"com.google.android.youtube.vr.oculus/1.65.10 (Linux; U; Android 12L; en_US)"},
		{map[string]any{"clientName": "ANDROID", "clientVersion": "20.10.38", "androidSdkVersion": 35, "hl": "en", "gl": "US"},
			"com.google.android.youtube/20.10.38 (Linux; U; Android 15)"},
		{map[string]any{"clientName": "IOS", "clientVersion": "20.10.5", "deviceMake": "Apple", "deviceModel": "iPhone16,2", "osName": "iPhone OS", "osVersion": "18.1", "hl": "en", "gl": "US"},
			"com.google.ios.youtube/20.10.5 (iPhone16,2; U; CPU iPhone OS 18_1 like Mac OS X;)"},
	}
	// VISIONOS/ANDROID_VR answer LOGIN_REQUIRED ("confirm you're not a
	// bot") when no visitorData is sent (verified 2026-12-29; before that
	// they answered OK without one). Every player response carries a fresh
	// visitorData in responseContext - even a LOGIN_REQUIRED one - so
	// capture it and retry the same client with it. One capture then
	// serves all remaining clients (and works across clients).
	var lastErr error
	var visitorData string
	for _, c := range clients {
		for attempt := 0; attempt < 2; attempt++ {
			usedVD := visitorData
			pr, err := innertubePlayer(id, c.client, c.ua, usedVD)
			if err != nil {
				lastErr = err
				break
			}
			if vd := pr.ResponseContext.VisitorData; vd != "" {
				visitorData = vd
			}
			status := pr.PlayabilityStatus.Status
			if status != "" && status != "OK" {
				lastErr = fmt.Errorf("playability: %s (%s)", status, pr.PlayabilityStatus.Reason)
				if visitorData != usedVD {
					continue // retry this client with the captured visitorData
				}
				break
			}
			res := resolvedFromPlayer(id, pr)
			if len(res.Formats) == 0 {
				lastErr = errors.New("no direct formats found (signatureCipher?)")
				break
			}
			if _, err := pickFormat(res); err != nil {
				lastErr = err
				break
			}
			res.Source = "native"
			return res, nil
		}
	}
	if lastErr == nil {
		lastErr = errors.New("no playable stream found")
	}
	return nil, lastErr
}

func resolvedFromPlayer(id string, pr *playerResponse) *resolvedTrack {
	res := &resolvedTrack{
		ID:     pr.VideoDetails.VideoID,
		Title:  pr.VideoDetails.Title,
		Author: pr.VideoDetails.Author,
		Source: "native",
	}
	if res.ID == "" {
		res.ID = id
	}
	if n, err := strconv.Atoi(pr.VideoDetails.LengthSeconds); err == nil {
		res.Duration = n
	}
	if th := pr.VideoDetails.Thumbnail.Thumbnails; len(th) > 0 {
		res.ThumbURL = th[len(th)-1].URL
	}
	if res.ThumbURL == "" && res.ID != "" {
		res.ThumbURL = "https://i.ytimg.com/vi/" + res.ID + "/hqdefault.jpg"
	}
	raw := append(append([]innertubeFormat{}, pr.StreamingData.AdaptiveFormats...), pr.StreamingData.Formats...)
	for _, f := range raw {
		if f.URL == "" {
			continue // signatureCipher: not deciphered in this build
		}
		abr := int64(f.AverageBitrate)
		if abr == 0 {
			abr = int64(f.Bitrate)
		}
		var size int64
		if f.ContentLength != "" {
			size, _ = strconv.ParseInt(f.ContentLength, 10, 64)
		}
		af := audioFormat{
			ID:        strconv.Itoa(f.Itag),
			URL:       f.URL,
			Ext:       extFromMime(f.MimeType),
			Mime:      f.MimeType,
			ACodec:    codecFromMime(f.MimeType),
			ABRbps:    abr,
			Size:      size,
			Width:     f.Width,
			Height:    f.Height,
			FPS:       f.FPS,
			AudioOnly: isAudioFormat(f),
		}
		if !af.AudioOnly {
			af.VCodec = vcodecFromMime(f.MimeType)
			if af.ACodec == "" {
				af.ABRbps = 0 // video-only: bitrate field is total, not audio
			}
		}
		res.Formats = append(res.Formats, af)
	}
	return res
}

var innertubePlayerURLs = []string{
	"https://youtubei.googleapis.com/youtubei/v1/player?prettyPrint=false&key=AIzaSyA8eiZmM1FaDVjRy-df2KTyQ_vz_yYM39w",
	"https://www.youtube.com/youtubei/v1/player?prettyPrint=false",
}

func innertubePlayer(videoID string, client map[string]any, ua, visitorData string) (*playerResponse, error) {
	cli := make(map[string]any, len(client)+1)
	for k, v := range client {
		cli[k] = v
	}
	if visitorData != "" {
		cli["visitorData"] = visitorData
	}
	body := map[string]any{
		"context":        map[string]any{"client": cli},
		"videoId":        videoID,
		"contentCheckOk": true,
		"racyCheckOk":    true,
	}
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	endpoints := innertubePlayerURLs
	var lastErr error
	for _, ep := range endpoints {
		req, err := http.NewRequest("POST", ep, bytes.NewReader(b))
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", ua)
		if visitorData != "" {
			req.Header.Set("X-Goog-Visitor-Id", visitorData)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		raw, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != 200 {
			lastErr = fmt.Errorf("player API HTTP %d: %s", resp.StatusCode, truncate(string(raw), 200))
			continue
		}
		var pr playerResponse
		if err := json.Unmarshal(raw, &pr); err != nil {
			lastErr = err
			continue
		}
		return &pr, nil
	}
	return nil, lastErr
}

func extFromMime(mime string) string {
	m := strings.ToLower(mime)
	switch {
	case strings.Contains(m, "audio/mp4"), strings.Contains(m, "video/mp4"):
		return "m4a"
	case strings.Contains(m, "audio/webm"), strings.Contains(m, "video/webm"):
		return "webm"
	case strings.Contains(m, "audio/ogg"):
		return "opus"
	case strings.Contains(m, "audio/mpeg"):
		return "mp3"
	default:
		if i := strings.Index(m, "/"); i >= 0 {
			return m[i+1:]
		}
		return ""
	}
}

func codecFromMime(mime string) string {
	if i := strings.Index(mime, `codecs="`); i >= 0 {
		rest := mime[i+len(`codecs="`):]
		if j := strings.Index(rest, `"`); j >= 0 {
			codecs := strings.Split(rest[:j], ",")
			for idx := range codecs {
				codecs[idx] = strings.TrimSpace(codecs[idx])
			}
			if strings.HasPrefix(strings.ToLower(mime), "audio/") {
				return codecs[0]
			}
			// video mime: find the audio codec token, if any (progressive)
			for _, c := range codecs {
				if strings.HasPrefix(c, "mp4a") || strings.HasPrefix(c, "opus") || strings.HasPrefix(c, "mp3") || strings.HasPrefix(c, "aac") {
					return c
				}
			}
			return ""
		}
	}
	m := strings.ToLower(mime)
	switch {
	case strings.Contains(m, "audio/mp4"):
		return "mp4a.40.2"
	case strings.Contains(m, "audio/webm"):
		return "opus"
	case strings.Contains(m, "audio/mpeg"):
		return "mp3"
	}
	return ""
}

func vcodecFromMime(mime string) string {
	if !strings.HasPrefix(strings.ToLower(mime), "video/") {
		return ""
	}
	if i := strings.Index(mime, `codecs="`); i >= 0 {
		rest := mime[i+len(`codecs="`):]
		if j := strings.Index(rest, `"`); j >= 0 {
			return strings.TrimSpace(strings.Split(rest[:j], ",")[0])
		}
	}
	return "video"
}

func isAudioFormat(f innertubeFormat) bool {
	mime := strings.ToLower(f.MimeType)
	if strings.HasPrefix(mime, "audio/") {
		return true
	}
	if f.QualityLabel == "" && f.AudioQuality != "" {
		return true
	}
	return false
}

// --- yt-dlp resolver ---

type flexString string

func (s *flexString) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '"' {
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return err
		}
		*s = flexString(str)
		return nil
	}
	*s = flexString(string(b))
	return nil
}

type ytdlpInfo struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Uploader  string `json:"uploader"`
	Artist    string `json:"artist"`
	Duration  int    `json:"duration"`
	Thumbnail string `json:"thumbnail"`
	Formats   []struct {
		FormatID       flexString `json:"format_id"`
		URL            string     `json:"url"`
		Ext            string     `json:"ext"`
		ACodec         string     `json:"acodec"`
		VCodec         string     `json:"vcodec"`
		ABR            float64    `json:"abr"`
		TBR            float64    `json:"tbr"`
		Filesize       int64      `json:"filesize"`
		FilesizeApprox int64      `json:"filesize_approx"`
		Width          int        `json:"width"`
		Height         int        `json:"height"`
		FPS            float64    `json:"fps"`
		FormatNote     string     `json:"format_note"`
	} `json:"formats"`
}

// resolveWithYtDlp tries the visionos Innertube client first: its format
// URLs are served by googlevideo at full speed with bounded ranges, while
// some other clients' URLs 403 without a PO token. Falls back to yt-dlp's
// default client mix if visionos yields nothing.
func resolveWithYtDlp(id string) (*resolvedTrack, error) {
	res, err := resolveYtDlpMode(id, true)
	if err == nil && len(res.Formats) > 0 {
		return res, nil
	}
	return resolveYtDlpPlain(id)
}

func resolveYtDlpPlain(id string) (*resolvedTrack, error) {
	return resolveYtDlpMode(id, false)
}

func resolveYtDlpMode(id string, visionos bool) (*resolvedTrack, error) {
	ytdlp := findYtDlp()
	if ytdlp == "" {
		return nil, errors.New("yt-dlp not found (needed as fallback)")
	}
	videoURL := "https://www.youtube.com/watch?v=" + id
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	ytArgs := []string{"--no-warnings", "--no-playlist", "-J"}
	if visionos {
		ytArgs = append(ytArgs, "--extractor-args", "youtube:player_client=visionos")
	}
	ytArgs = append(ytArgs, videoURL)
	cmd := exec.CommandContext(ctx, ytdlp, ytArgs...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("yt-dlp: %v: %s", err, truncate(strings.TrimSpace(stderr.String()), 300))
	}
	var info ytdlpInfo
	if err := json.Unmarshal(stdout.Bytes(), &info); err != nil {
		return nil, fmt.Errorf("yt-dlp json: %w", err)
	}
	res := &resolvedTrack{
		ID:       info.ID,
		Title:    info.Title,
		Author:   info.Artist,
		Duration: info.Duration,
		ThumbURL: info.Thumbnail,
		Source:   "yt-dlp",
		Visionos: visionos,
	}
	if res.Author == "" {
		res.Author = info.Uploader
	}
	if res.ID == "" {
		res.ID = id
	}
	for _, f := range info.Formats {
		hasAudio := f.ACodec != "" && f.ACodec != "none"
		hasVideo := f.VCodec != "" && f.VCodec != "none"
		if f.URL == "" || (!hasAudio && !hasVideo) {
			continue
		}
		if strings.Contains(strings.ToLower(f.FormatNote), "storyboard") || f.Ext == "mhtml" {
			continue
		}
		abr := int64(f.ABR * 1000)
		audioOnly := !hasVideo
		if abr == 0 && audioOnly {
			abr = int64(f.TBR * 1000)
		}
		size := f.Filesize
		if size == 0 {
			size = f.FilesizeApprox
		}
		res.Formats = append(res.Formats, audioFormat{
			ID:        string(f.FormatID),
			URL:       f.URL,
			Ext:       f.Ext,
			ACodec:    f.ACodec,
			VCodec:    f.VCodec,
			ABRbps:    abr,
			Size:      size,
			Width:     f.Width,
			Height:    f.Height,
			FPS:       int(f.FPS),
			AudioOnly: audioOnly,
		})
	}
	if len(res.Formats) == 0 {
		return nil, errors.New("yt-dlp returned no audio/video formats")
	}
	return res, nil
}

func findYtDlp() string {
	p, err := exec.LookPath("yt-dlp")
	if err == nil {
		return p
	}
	return ""
}

func findFFmpeg() string {
	p, err := exec.LookPath("ffmpeg")
	if err == nil {
		return p
	}
	return ""
}

// --- Format picking ---

func formatScore(f audioFormat) float64 {
	score := float64(f.ABRbps)
	if score == 0 {
		score = 64000
	}
	switch cfg.audioFormat {
	case "opus":
		if f.ACodec == "opus" {
			score *= 1.6
		}
	case "m4a":
		if strings.Contains(f.ACodec, "mp4a") || strings.Contains(f.ACodec, "aac") {
			score *= 1.6
		}
	case "orig":
		if strings.Contains(f.ACodec, "mp4a") {
			score *= 1.08 // slight compat preference on near-ties
		}
	}
	if !f.AudioOnly && f.VCodec != "" && f.VCodec != "none" {
		score *= 0.6 // combined audio+video: last resort, we throw video away
	}
	return score
}

func sortedFormats(formats []audioFormat) []audioFormat {
	out := append([]audioFormat{}, formats...)
	sort.SliceStable(out, func(i, j int) bool {
		// Audio-only always beats combined/video formats: their bitrate
		// fields are totals (video+audio) and would dwarf real audio.
		if out[i].AudioOnly != out[j].AudioOnly {
			return out[i].AudioOnly
		}
		si, sj := formatScore(out[i]), formatScore(out[j])
		if si != sj {
			return si > sj
		}
		return out[i].ABRbps > out[j].ABRbps
	})
	return out
}

func pickFormat(res *resolvedTrack) (audioFormat, error) {
	if len(res.Formats) == 0 {
		return audioFormat{}, errors.New("no audio formats found")
	}
	if cfg.formatID != "" {
		for _, f := range res.Formats {
			if f.ID == cfg.formatID {
				return f, nil
			}
		}
		return audioFormat{}, fmt.Errorf("format %s not available (try -F)", cfg.formatID)
	}
	return sortedFormats(res.Formats)[0], nil
}

// --- Video format picking (bestvideo + bestaudio, stream-copy merge) ---

type videoPair struct {
	Video     audioFormat
	Audio     audioFormat
	Container string
	Combined  bool // single progressive file, no merge needed
}

func hasACodec(f audioFormat) bool { return f.ACodec != "" && f.ACodec != "none" }
func hasVCodec(f audioFormat) bool { return f.VCodec != "" && f.VCodec != "none" }

func vcodecHasPrefix(vcodecs string, prefixes ...string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(vcodecs, p) {
			return true
		}
	}
	return false
}

func containerForPair(v, a audioFormat) string {
	if cfg.mergeFormat != "" && cfg.mergeFormat != "auto" {
		return cfg.mergeFormat
	}
	switch {
	case vcodecHasPrefix(v.VCodec, "avc1", "avc"):
		return "mp4"
	case vcodecHasPrefix(v.VCodec, "vp09", "vp9"):
		if a.ACodec == "opus" {
			return "webm"
		}
		return "mkv"
	case vcodecHasPrefix(v.VCodec, "av01"):
		if a.ACodec == "opus" {
			return "webm"
		}
		return "mkv"
	default:
		return "mkv"
	}
}

func videoEligibleForContainer(v audioFormat, container string) bool {
	switch container {
	case "mp4":
		return vcodecHasPrefix(v.VCodec, "avc1", "avc", "av01")
	case "webm":
		return vcodecHasPrefix(v.VCodec, "vp09", "vp9", "av01")
	default: // mkv, auto
		return true
	}
}

func videoCodecScore(v audioFormat) int {
	c := cfg.mergeFormat
	switch {
	case c == "mp4":
		switch {
		case vcodecHasPrefix(v.VCodec, "avc1", "avc"):
			return 100
		case vcodecHasPrefix(v.VCodec, "av01"):
			return 80
		}
		return 0
	case c == "webm":
		switch {
		case vcodecHasPrefix(v.VCodec, "vp09", "vp9"):
			return 100
		case vcodecHasPrefix(v.VCodec, "av01"):
			return 80
		}
		return 0
	default: // auto / mkv: prefer widely compatible avc, then vp9, then av1
		switch {
		case vcodecHasPrefix(v.VCodec, "avc1", "avc"):
			return 100
		case vcodecHasPrefix(v.VCodec, "vp09", "vp9"):
			return 90
		case vcodecHasPrefix(v.VCodec, "av01"):
			return 80
		}
		return 50
	}
}

func pickAudioForContainer(res *resolvedTrack, container string) (audioFormat, bool) {
	var cands []audioFormat
	for _, f := range res.Formats {
		if f.AudioOnly && f.URL != "" {
			cands = append(cands, f)
		}
	}
	if len(cands) == 0 {
		return audioFormat{}, false
	}
	score := func(f audioFormat) float64 {
		s := float64(f.ABRbps)
		if s == 0 {
			s = 64000
		}
		switch container {
		case "mp4":
			if strings.Contains(f.ACodec, "mp4a") || strings.Contains(f.ACodec, "aac") {
				s *= 1.5
			}
		case "webm":
			if f.ACodec == "opus" {
				s *= 1.5
			}
		}
		return s
	}
	sort.SliceStable(cands, func(i, j int) bool { return score(cands[i]) > score(cands[j]) })
	return cands[0], true
}

func pickVideoPairs(res *resolvedTrack) ([]videoPair, error) {
	if len(res.Formats) == 0 {
		return nil, errors.New("no formats found")
	}
	if cfg.formatID != "" {
		for _, f := range res.Formats {
			if f.ID != cfg.formatID {
				continue
			}
			if f.AudioOnly || !hasVCodec(f) {
				return nil, fmt.Errorf("format %s is audio-only (with --video, -f must be a video/combined format)", cfg.formatID)
			}
			if hasACodec(f) {
				return []videoPair{{Video: f, Audio: f, Container: containerForPair(f, f), Combined: true}}, nil
			}
			cont := containerForPair(f, audioFormat{})
			aud, ok := pickAudioForContainer(res, cont)
			if !ok {
				return nil, errors.New("no audio format to pair with video")
			}
			cont = containerForPair(f, aud)
			return []videoPair{{Video: f, Audio: aud, Container: cont}}, nil
		}
		return nil, fmt.Errorf("format %s not available (try -F)", cfg.formatID)
	}

	var videos []audioFormat
	for _, f := range res.Formats {
		if hasVCodec(f) && f.URL != "" {
			videos = append(videos, f)
		}
	}
	if len(videos) == 0 {
		return nil, errors.New("no video formats found (try -F)")
	}
	sort.SliceStable(videos, func(i, j int) bool {
		a, b := videos[i], videos[j]
		if a.Height != b.Height {
			return a.Height > b.Height
		}
		if a.FPS != b.FPS {
			return a.FPS > b.FPS
		}
		if sa, sb := videoCodecScore(a), videoCodecScore(b); sa != sb {
			return sa > sb
		}
		// Prefer separate streams over progressive at equal quality.
		if hasACodec(a) != hasACodec(b) {
			return hasACodec(b)
		}
		return a.Size > b.Size
	})

	var pairs []videoPair
	for _, v := range videos {
		if cfg.maxHeight > 0 && v.Height > cfg.maxHeight {
			continue
		}
		if hasACodec(v) {
			cont := containerForPair(v, v)
			if !videoEligibleForContainer(v, cont) {
				continue
			}
			pairs = append(pairs, videoPair{Video: v, Audio: v, Container: cont, Combined: true})
			continue
		}
		cont := containerForPair(v, audioFormat{})
		aud, ok := pickAudioForContainer(res, cont)
		if !ok {
			continue
		}
		cont = containerForPair(v, aud)
		if !videoEligibleForContainer(v, cont) {
			continue
		}
		pairs = append(pairs, videoPair{Video: v, Audio: aud, Container: cont})
	}
	if len(pairs) == 0 {
		if cfg.maxHeight > 0 {
			return nil, fmt.Errorf("no video format at or below %dp with a compatible audio track (raise --max-height or try --merge-format mkv)", cfg.maxHeight)
		}
		return nil, errors.New("no compatible video+audio pair found (try --merge-format mkv)")
	}
	return pairs, nil
}

func targetExtFor(f audioFormat) string {
	if cfg.audioFormat != "orig" {
		return cfg.audioFormat
	}
	ext := f.Ext
	if ext == "mp4" {
		return "m4a"
	}
	if ext != "" {
		return ext
	}
	return extFromMime(f.Mime)
}

func printFormats(res *resolvedTrack) {
	fmt.Printf("formats for %s (%s)\n", res.Title, res.ID)
	fmt.Printf("%-6s %-6s %-14s %-12s %7s %8s %10s  %s\n", "ID", "EXT", "VCODEC", "ACODEC", "HEIGHT", "ABR", "SIZE", "NOTE")
	list := sortedFormats(res.Formats)
	if cfg.video {
		list = append([]audioFormat{}, res.Formats...)
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].Height != list[j].Height {
				return list[i].Height > list[j].Height
			}
			return list[i].Size > list[j].Size
		})
	}
	for _, f := range list {
		note := "audio"
		if hasVCodec(f) && hasACodec(f) {
			note = "video+audio"
		} else if hasVCodec(f) {
			note = "video"
		}
		height := "-"
		if f.Height > 0 {
			height = strconv.Itoa(f.Height)
			if f.FPS > 0 {
				height += "p" + strconv.Itoa(f.FPS)
			}
		}
		fmt.Printf("%-6s %-6s %-14s %-12s %7s %6dk %10s  %s\n", f.ID, f.Ext, truncate(f.VCodec, 14), truncate(f.ACodec, 12), height, f.ABRbps/1000, humanSize(f.Size), note)
	}
}

// --- Download ---

func downloadVideoPair(res *resolvedTrack, pair videoPair, playlistIndex int) error {
	ext := pair.Container
	finalPath, err := outputPath(res, pair.Video, ext, playlistIndex)
	if err != nil {
		return err
	}
	if st, err := os.Stat(finalPath); err == nil && st.Size() > 0 && !cfg.overwrite {
		fmt.Println("skip (exists):", finalPath)
		return errSkipped
	}
	if err := os.MkdirAll(filepath.Dir(finalPath), 0o755); err != nil {
		return err
	}
	if cfg.embedThumb {
		fmt.Fprintln(os.Stderr, "warning: --embed-thumbnail is not supported for video downloads, skipping cover")
	}

	fmt.Printf("[download] %s -> %s\n", res.Title, finalPath)

	if pair.Combined {
		part := finalPath + ".part"
		if err := downloadStream(pair.Video.URL, part, pair.Video.Size, res.Title); err != nil {
			return err
		}
		if err := os.Rename(part, finalPath); err != nil {
			return err
		}
		fmt.Println("saved:", finalPath)
		return nil
	}

	vExt := pair.Video.Ext
	if vExt == "" {
		vExt = extFromMime(pair.Video.Mime)
	}
	if vExt == "" {
		vExt = "video"
	}
	aExt := pair.Audio.Ext
	if aExt == "" {
		aExt = extFromMime(pair.Audio.Mime)
	}
	if aExt == "" {
		aExt = "audio"
	}
	vPart := finalPath + ".video." + vExt + ".part"
	aPart := finalPath + ".audio." + aExt + ".part"

	if err := downloadStream(pair.Video.URL, vPart, pair.Video.Size, res.Title+" [video]"); err != nil {
		return err
	}
	if err := downloadStream(pair.Audio.URL, aPart, pair.Audio.Size, res.Title+" [audio]"); err != nil {
		return err
	}

	tmpOut := finalPath + ".tmp." + ext
	if err := mergeVideoAudio(vPart, aPart, tmpOut, res); err != nil {
		return err // keep .part files for resume/retry
	}
	if err := os.Remove(vPart); err != nil {
		return err
	}
	if err := os.Remove(aPart); err != nil {
		return err
	}
	if err := os.Rename(tmpOut, finalPath); err != nil {
		return err
	}
	fmt.Println("saved:", finalPath)
	return nil
}

func mergeVideoAudio(videoPath, audioPath, dst string, res *resolvedTrack) error {
	ffmpeg := findFFmpeg()
	if ffmpeg == "" {
		return errors.New("ffmpeg not found (needed to merge video+audio)")
	}
	args := []string{"-nostdin", "-y", "-v", "error", "-i", videoPath, "-i", audioPath,
		"-map", "0:v:0", "-map", "1:a:0", "-c", "copy"}
	if cfg.embedMetadata {
		args = append(args, "-metadata", "title="+res.Title)
		if res.Author != "" {
			args = append(args, "-metadata", "artist="+res.Author)
		}
	}
	args = append(args, dst)
	cmd := exec.Command(ffmpeg, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ffmpeg merge: %v: %s", err, truncate(strings.TrimSpace(stderr.String()), 400))
	}
	return nil
}

func downloadTrack(res *resolvedTrack, f audioFormat, playlistIndex int) error {
	ext := targetExtFor(f)
	finalPath, err := outputPath(res, f, ext, playlistIndex)
	if err != nil {
		return err
	}
	if st, err := os.Stat(finalPath); err == nil && st.Size() > 0 && !cfg.overwrite {
		fmt.Println("skip (exists):", finalPath)
		return errSkipped
	}
	if err := os.MkdirAll(filepath.Dir(finalPath), 0o755); err != nil {
		return err
	}

	fmt.Printf("[download] %s -> %s\n", res.Title, finalPath)
	part := finalPath + ".part"
	if err := downloadStream(f.URL, part, f.Size, res.Title); err != nil {
		return err
	}

	thumbOK := ext == "mp3" || ext == "m4a" || ext == "flac"
	if cfg.embedThumb && !thumbOK {
		fmt.Fprintln(os.Stderr, "warning: --embed-thumbnail not supported for", ext, ", skipping cover")
	}
	needsFFmpeg := cfg.audioFormat != "orig" || (cfg.embedThumb && thumbOK)
	if !needsFFmpeg {
		if err := os.Rename(part, finalPath); err != nil {
			return err
		}
		fmt.Println("saved:", finalPath)
		return nil
	}

	tmpOut := finalPath + ".tmp." + ext
	if err := convertAudio(part, tmpOut, res, f, ext, thumbOK); err != nil {
		return err // keep .part for resume/retry
	}
	if err := os.Remove(part); err != nil {
		return err
	}
	if err := os.Rename(tmpOut, finalPath); err != nil {
		return err
	}
	fmt.Println("saved:", finalPath)
	return nil
}

func downloadStream(rawURL, dest string, totalHint int64, label string) error {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * time.Second)
		}
		if err := downloadOnce(rawURL, dest, totalHint, label); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}
	return fmt.Errorf("download failed after 3 attempts: %w", lastErr)
}

// downloadOnce fetches the file in bounded Range chunks (10 MiB, like
// yt-dlp). This matters: googlevideo throttles plain GETs to a crawl and
// rejects open-ended ranges, while bounded ranges run at full speed.
func downloadOnce(rawURL, dest string, totalHint int64, label string) error {
	const chunkSize = 10 << 20

	var offset int64
	if st, err := os.Stat(dest); err == nil {
		offset = st.Size()
	}
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := out.Seek(offset, io.SeekStart); err != nil {
		return err
	}

	client := &http.Client{} // no total timeout: large/slow downloads are fine
	total := totalHint
	lastPrint := time.Time{}
	buf := make([]byte, 64*1024)

	copyBody := func(body io.Reader, written *int64) error {
		for {
			n, rerr := body.Read(buf)
			if n > 0 {
				if _, werr := out.Write(buf[:n]); werr != nil {
					return werr
				}
				*written += int64(n)
				if time.Since(lastPrint) >= 200*time.Millisecond {
					printProgress(label, *written, total)
					lastPrint = time.Now()
				}
			}
			if rerr == io.EOF {
				return nil
			}
			if rerr != nil {
				return rerr
			}
		}
	}

	for {
		if total > 0 && offset >= total {
			break
		}
		end := offset + chunkSize - 1
		if total > 0 && end > total-1 {
			end = total - 1
		}
		req, err := http.NewRequestWithContext(context.Background(), "GET", rawURL, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
		req.Header.Set("Accept-Encoding", "identity")
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, end))

		resp, err := client.Do(req)
		if err != nil {
			return err
		}

		switch resp.StatusCode {
		case http.StatusPartialContent:
			if t, ok := parseContentRangeTotal(resp.Header.Get("Content-Range")); ok {
				total = t
			}
			before := offset
			if err := copyBody(resp.Body, &offset); err != nil {
				resp.Body.Close()
				return err
			}
			resp.Body.Close()
			if offset == before {
				return fmt.Errorf("empty chunk at offset %d", offset)
			}
			// loop: next chunk, or done when offset reaches total/EOF chunk
			if total > 0 && offset >= total {
				break
			}
			if offset-before < end-before+1 && total == 0 {
				// short read with unknown total: assume EOF
				break
			}
		case http.StatusOK:
			// Server ignored Range and sent the whole file from byte 0.
			if err := out.Truncate(0); err != nil {
				resp.Body.Close()
				return err
			}
			if _, err := out.Seek(0, io.SeekStart); err != nil {
				resp.Body.Close()
				return err
			}
			offset = 0
			if resp.ContentLength >= 0 {
				total = resp.ContentLength
			}
			if err := copyBody(resp.Body, &offset); err != nil {
				resp.Body.Close()
				return err
			}
			resp.Body.Close()
			// whole file received in one go
			goto done
		case http.StatusRequestedRangeNotSatisfiable:
			resp.Body.Close()
			if offset > 0 {
				goto done // requested past EOF: we already have everything
			}
			return fmt.Errorf("HTTP %d", resp.StatusCode)
		default:
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
			resp.Body.Close()
			return fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(body), 200))
		}
	}
done:
	if err := out.Close(); err != nil {
		return err
	}
	printProgress(label, offset, total)
	fmt.Fprintln(os.Stderr)
	if total > 0 && offset != total {
		return fmt.Errorf("incomplete download: %d of %d bytes", offset, total)
	}
	return nil
}

var contentRangeRe = regexp.MustCompile(`bytes \d+-\d+/(\d+|\*)`)

func parseContentRangeTotal(v string) (int64, bool) {
	m := contentRangeRe.FindStringSubmatch(v)
	if m == nil || m[1] == "*" {
		return 0, false
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	return n, err == nil
}

func printProgress(label string, done, total int64) {
	if total > 0 {
		pct := float64(done) * 100 / float64(total)
		fmt.Fprintf(os.Stderr, "\r%s: %.1f%% of %s (%s)   ", truncate(label, 40), pct, humanSize(total), humanSize(done))
	} else {
		fmt.Fprintf(os.Stderr, "\r%s: %s   ", truncate(label, 40), humanSize(done))
	}
}

func humanSize(n int64) string {
	if n <= 0 {
		return "-"
	}
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for n/div >= unit && exp < 6 {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// --- ffmpeg conversion ---

func convertAudio(src, dst string, res *resolvedTrack, f audioFormat, ext string, thumbOK bool) error {
	ffmpeg := findFFmpeg()
	if ffmpeg == "" {
		return fmt.Errorf("ffmpeg not found (needed for .%s; use --audio-format orig to keep source)", ext)
	}

	thumbPath := ""
	if cfg.embedThumb && thumbOK && res.ThumbURL != "" {
		if tp, err := downloadThumb(res); err != nil {
			fmt.Fprintln(os.Stderr, "warning: thumbnail:", err)
		} else {
			thumbPath = tp
			defer os.Remove(tp)
		}
	}

	codecArgs, err := codecArgsFor(ext, f)
	if err != nil {
		return err
	}
	args := []string{"-nostdin", "-y", "-v", "error", "-i", src}
	if thumbPath != "" {
		args = append(args, "-i", thumbPath)
	}
	args = append(args, "-map", "0:a:0")
	if thumbPath != "" {
		args = append(args, "-map", "1:v:0")
	}
	args = append(args, codecArgs...)
	if cfg.embedMetadata {
		args = append(args, "-metadata", "title="+res.Title)
		if res.Author != "" {
			args = append(args, "-metadata", "artist="+res.Author)
		}
	}
	if thumbPath != "" {
		args = append(args, "-c:v", "copy", "-disposition:v", "attached_pic")
	}
	args = append(args, dst)

	cmd := exec.Command(ffmpeg, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ffmpeg: %v: %s", err, truncate(strings.TrimSpace(stderr.String()), 400))
	}
	return nil
}

func codecArgsFor(ext string, f audioFormat) ([]string, error) {
	isCopy := ext == "orig" ||
		(ext == "opus" && f.ACodec == "opus") ||
		(ext == "m4a" && (strings.Contains(f.ACodec, "mp4a") || strings.Contains(f.ACodec, "aac"))) ||
		(ext == "mp3" && f.ACodec == "mp3") ||
		(ext == "flac" && f.ACodec == "flac") ||
		(ext == "wav" && strings.Contains(f.ACodec, "pcm"))
	if isCopy {
		return []string{"-c:a", "copy"}, nil
	}
	kbps, err := audioBitrateKbps()
	if err != nil {
		return nil, err
	}
	switch ext {
	case "mp3":
		if kbps == 0 && cfg.audioQuality == "" {
			return []string{"-c:a", "libmp3lame", "-q:a", "2"}, nil // VBR ~190k
		}
		if kbps == 0 {
			kbps = 320
		}
		return []string{"-c:a", "libmp3lame", "-b:a", strconv.Itoa(kbps) + "k"}, nil
	case "m4a":
		if kbps == 0 {
			kbps = 192
		}
		return []string{"-c:a", "aac", "-b:a", strconv.Itoa(kbps) + "k"}, nil
	case "opus":
		if kbps == 0 {
			kbps = 160
		}
		return []string{"-c:a", "libopus", "-vbr", "on", "-b:a", strconv.Itoa(kbps) + "k"}, nil
	case "flac":
		return []string{"-c:a", "flac", "-compression_level", "5"}, nil
	case "wav":
		return []string{"-c:a", "pcm_s16le"}, nil
	case "orig":
		return []string{"-c:a", "copy"}, nil
	}
	return nil, fmt.Errorf("unsupported target format %q", ext)
}

func downloadThumb(res *resolvedTrack) (string, error) {
	candidates := []string{}
	seen := map[string]bool{}
	add := func(u string) {
		if u != "" && !seen[u] {
			seen[u] = true
			candidates = append(candidates, u)
		}
	}
	add(res.ThumbURL)
	if res.ID != "" {
		add("https://i.ytimg.com/vi/" + res.ID + "/maxresdefault.jpg")
		add("https://i.ytimg.com/vi/" + res.ID + "/hqdefault.jpg")
	}
	client := &http.Client{Timeout: 15 * time.Second}
	var lastErr error
	for _, u := range candidates {
		resp, err := client.Get(u)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			lastErr = fmt.Errorf("%s: HTTP %d", u, resp.StatusCode)
			continue
		}
		tf, err := os.CreateTemp("", "ytdlp-go-thumb-*.jpg")
		if err != nil {
			resp.Body.Close()
			return "", err
		}
		n, err := io.Copy(tf, io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		tf.Close()
		if err != nil {
			os.Remove(tf.Name())
			return "", err
		}
		if n == 0 {
			os.Remove(tf.Name())
			lastErr = errors.New("empty thumbnail")
			continue
		}
		return tf.Name(), nil
	}
	if lastErr == nil {
		lastErr = errors.New("no thumbnail URL")
	}
	return "", lastErr
}

// --- Output path / template ---

func outputDir() string {
	dir := cfg.outDir
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, "Music")
	} else {
		dir = expandHome(dir)
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return dir
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		if p == "~" {
			return home
		}
		return filepath.Join(home, p[2:])
	}
	return os.ExpandEnv(p)
}

func outputPath(res *resolvedTrack, f audioFormat, ext string, playlistIndex int) (string, error) {
	if cfg.output != "" {
		expanded := expandTemplate(cfg.output, res, ext, playlistIndex)
		expanded = expandHome(expanded)
		if !filepath.IsAbs(expanded) {
			expanded = filepath.Join(outputDir(), expanded)
		}
		if !strings.Contains(cfg.output, "%(") {
			// plain path: make sure extension matches target
			cur := filepath.Ext(expanded)
			if cur == "" {
				expanded += "." + ext
			} else if cur != "."+ext {
				expanded = strings.TrimSuffix(expanded, cur) + "." + ext
			}
		}
		return expanded, nil
	}
	name := sanitizeFilename(res.Title)
	if playlistIndex > 0 {
		name = fmt.Sprintf("%03d - %s", playlistIndex, name)
	}
	return filepath.Join(outputDir(), name+"."+ext), nil
}

var templateRe = regexp.MustCompile(`%\((\w+)\)([0-9]*d|s)`)

func expandTemplate(tmpl string, res *resolvedTrack, ext string, playlistIndex int) string {
	fields := map[string]string{
		"title":          sanitizeFilename(res.Title),
		"id":             res.ID,
		"uploader":       sanitizeFilename(res.Author),
		"author":         sanitizeFilename(res.Author),
		"artist":         sanitizeFilename(res.Author),
		"ext":            ext,
		"duration":       strconv.Itoa(res.Duration),
		"playlist_index": strconv.Itoa(playlistIndex),
		"format_id":      "",
		"video_id":       res.ID,
	}
	return templateRe.ReplaceAllStringFunc(tmpl, func(m string) string {
		parts := templateRe.FindStringSubmatch(m)
		name, verb := parts[1], parts[2]
		val, ok := fields[name]
		if !ok {
			return m // unknown token: leave as-is, visible in filename
		}
		if strings.HasSuffix(verb, "d") {
			widthStr := strings.TrimSuffix(verb, "d")
			n, _ := strconv.Atoi(val)
			if widthStr != "" {
				if w, err := strconv.Atoi(widthStr); err == nil {
					return fmt.Sprintf("%0*d", w, n)
				}
			}
			return strconv.Itoa(n)
		}
		return val
	})
}

func sanitizeFilename(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r < 32:
			return ' '
		case strings.ContainsRune(`/\:*?"<>|`, r):
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	s = strings.Trim(s, " .")
	if s == "" {
		return "untitled"
	}
	runes := []rune(s)
	if len(runes) > 180 {
		s = string(runes[:180])
		s = strings.Trim(s, " .")
	}
	return s
}

// --- Playlists ---

// selectPlaylistItems filters tracks by a yt-dlp style spec: "1-3,5,7-9"
// (1-based, inclusive). Items keep playlist order and their Index.
func selectPlaylistItems(tracks []track, spec string) ([]track, error) {
	want := map[int]bool{}
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("bad --playlist-items %q", spec)
		}
		if strings.Contains(part, "-") {
			bounds := strings.SplitN(part, "-", 2)
			lo, err1 := strconv.Atoi(strings.TrimSpace(bounds[0]))
			hi, err2 := strconv.Atoi(strings.TrimSpace(bounds[1]))
			if err1 != nil || err2 != nil || lo < 1 || hi < lo {
				return nil, fmt.Errorf("bad --playlist-items range %q", part)
			}
			for n := lo; n <= hi; n++ {
				want[n] = true
			}
		} else {
			n, err := strconv.Atoi(part)
			if err != nil || n < 1 {
				return nil, fmt.Errorf("bad --playlist-items item %q", part)
			}
			want[n] = true
		}
	}
	var out []track
	for i, tr := range tracks {
		if want[i+1] {
			out = append(out, tr)
		}
	}
	return out, nil
}

func extractPlaylist(playlistID string) ([]track, error) {
	tracks, err := extractPlaylistNative(playlistID)
	if err == nil && len(tracks) > 0 {
		return tracks, nil
	}
	if cfg.resolver == "native" {
		if err != nil {
			return nil, err
		}
		return tracks, nil
	}
	// yt-dlp fallback
	ytTracks, ytErr := extractPlaylistYtDlp(playlistID)
	if ytErr != nil {
		if err != nil {
			return nil, err
		}
		return nil, ytErr
	}
	return ytTracks, nil
}

func extractPlaylistYtDlp(playlistID string) ([]track, error) {
	ytdlp := findYtDlp()
	if ytdlp == "" {
		return nil, errors.New("yt-dlp not found (needed for playlist fallback)")
	}
	plURL := "https://www.youtube.com/playlist?list=" + playlistID
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, ytdlp, "--no-warnings", "--flat-playlist", "-J", plURL)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("yt-dlp playlist: %v: %s", err, truncate(strings.TrimSpace(stderr.String()), 300))
	}
	var pl struct {
		Entries []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
			URL   string `json:"url"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &pl); err != nil {
		return nil, err
	}
	var tracks []track
	seen := map[string]bool{}
	for _, e := range pl.Entries {
		id := e.ID
		if !isVideoID(id) && e.URL != "" {
			if parsed, err := parseVideoID(e.URL); err == nil {
				id = parsed
			}
		}
		if !isVideoID(id) || seen[id] {
			continue
		}
		seen[id] = true
		tracks = append(tracks, track{ID: id, Title: e.Title})
	}
	return tracks, nil
}

func extractPlaylistNative(playlistID string) ([]track, error) {
	var tracks []track
	seen := map[string]bool{}
	continuation := ""

	for page := 0; page < 50; page++ {
		var raw []byte
		var err error
		if continuation == "" {
			raw, err = browseRequest(map[string]any{
				"context": map[string]any{
					"client": map[string]any{
						"clientName": "WEB", "clientVersion": "2.20240501.00.00", "hl": "en", "gl": "US",
					},
				},
				"browseId": "VL" + strings.TrimPrefix(playlistID, "VL"),
			})
		} else {
			raw, err = browseRequest(map[string]any{
				"context": map[string]any{
					"client": map[string]any{
						"clientName": "WEB", "clientVersion": "2.20240501.00.00", "hl": "en", "gl": "US",
					},
				},
				"continuation": continuation,
			})
		}
		if err != nil {
			return nil, err
		}
		items, next := parsePlaylistPage(raw)
		for _, it := range items {
			id := it.PlaylistVideoRenderer.VideoID
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			title := ""
			if len(it.PlaylistVideoRenderer.Title.Runs) > 0 {
				title = it.PlaylistVideoRenderer.Title.Runs[0].Text
			}
			tracks = append(tracks, track{ID: id, Title: title})
		}
		if next == "" || len(items) == 0 {
			break
		}
		continuation = next
	}
	return tracks, nil
}

func browseRequest(body map[string]any) ([]byte, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest("POST", "https://www.youtube.com/youtubei/v1/browse?prettyPrint=false", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("browse API HTTP %d: %s", resp.StatusCode, truncate(string(raw), 200))
	}
	return raw, nil
}

func parsePlaylistPage(raw []byte) ([]playlistItem, string) {
	var br browseResponse
	if err := json.Unmarshal(raw, &br); err != nil {
		return nil, ""
	}
	var items []playlistItem
	for _, tab := range br.Contents.TwoColumnBrowseResultsRenderer.Tabs {
		for _, sec := range tab.TabRenderer.Content.SectionListRenderer.Contents {
			for _, c := range sec.ItemSectionRenderer.Contents {
				items = append(items, c.PlaylistVideoListRenderer.Contents...)
			}
		}
	}
	for _, act := range br.OnResponseReceivedActions {
		items = append(items, act.AppendContinuationItemsAction.ContinuationItems...)
	}

	var next string
	var videos []playlistItem
	for _, it := range items {
		if it.PlaylistVideoRenderer.VideoID != "" {
			videos = append(videos, it)
		}
		if tok := it.ContinuationItemRenderer.ContinuationEndpoint.ContinuationCommand.Token; tok != "" {
			next = tok
		}
	}
	return videos, next
}

// --- URL parsing ---

func parseVideoID(input string) (string, error) {
	input = strings.TrimSpace(input)
	if isVideoID(input) {
		return input, nil
	}
	u, err := url.Parse(input)
	if err != nil {
		return "", fmt.Errorf("bad url/id: %s", input)
	}
	host := strings.ToLower(u.Host)
	host = strings.TrimPrefix(host, "www.")
	host = strings.TrimPrefix(host, "m.")
	switch host {
	case "youtu.be":
		id := strings.Trim(strings.TrimPrefix(u.Path, "/"), "/")
		if isVideoID(id) {
			return id, nil
		}
	case "youtube.com", "music.youtube.com":
		if u.Path == "/watch" {
			id := u.Query().Get("v")
			if isVideoID(id) {
				return id, nil
			}
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) == 2 {
			switch parts[0] {
			case "shorts", "embed", "live", "v":
				if isVideoID(parts[1]) {
					return parts[1], nil
				}
			}
		}
	}
	re := regexp.MustCompile(`[?&]v=([a-zA-Z0-9_-]{11})`)
	if m := re.FindStringSubmatch(input); len(m) == 2 {
		return m[1], nil
	}
	return "", fmt.Errorf("cannot parse video id from: %s", input)
}

func parsePlaylistID(input string) (string, bool) {
	input = strings.TrimSpace(input)
	if strings.HasPrefix(input, "PL") || strings.HasPrefix(input, "UU") || strings.HasPrefix(input, "OLAK5uy_") || strings.HasPrefix(input, "RD") {
		if len(input) > 8 && !strings.Contains(input, " ") && !strings.Contains(input, "/") {
			return input, true
		}
	}
	u, err := url.Parse(input)
	if err != nil {
		return "", false
	}
	list := u.Query().Get("list")
	if list != "" {
		return list, true
	}
	return "", false
}

func isVideoID(s string) bool {
	if len(s) != 11 {
		return false
	}
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// --- Playback ---

func playStream(streamURL, title string) error {
	mpv := findMPV()
	if mpv == "" {
		return errors.New("mpv not found in PATH")
	}
	args := []string{"--no-video", "--term-osd-bar=yes", "--force-media-title=" + title, streamURL}
	fmt.Println("playing via mpv...")
	cmd := exec.Command(mpv, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	return cmd.Run()
}

func findMPV() string {
	p, err := exec.LookPath("mpv")
	if err == nil {
		return p
	}
	return ""
}

func truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

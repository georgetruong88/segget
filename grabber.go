package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Format is the subset of a yt-dlp format object we care about.
type Format struct {
	FormatID       string            `json:"format_id"`
	URL            string            `json:"url"`
	Ext            string            `json:"ext"`
	Protocol       string            `json:"protocol"`
	Vcodec         string            `json:"vcodec"`
	Acodec         string            `json:"acodec"`
	Height         int               `json:"height"`
	Width          int               `json:"width"`
	Tbr            float64           `json:"tbr"`
	Filesize       int64             `json:"filesize"`
	FilesizeApprox int64             `json:"filesize_approx"`
	HTTPHeaders    map[string]string `json:"http_headers"`
	Note           string            `json:"format_note"`
}

type ytdlpInfo struct {
	Title       string            `json:"title"`
	Ext         string            `json:"ext"`
	Extractor   string            `json:"extractor"`
	Formats     []Format          `json:"formats"`
	URL         string            `json:"url"` // present when the info itself is a single format
	Protocol    string            `json:"protocol"`
	HTTPHeaders map[string]string `json:"http_headers"`
}

// isProgressive reports whether a format is a single HTTP(S) file segget can
// accelerate (muxed video+audio, not an adaptive manifest).
func (f Format) isProgressive() bool {
	p := strings.ToLower(f.Protocol)
	if f.URL == "" || (p != "https" && p != "http" && p != "") {
		return false
	}
	if f.Vcodec == "none" || f.Acodec == "none" {
		return false // video-only or audio-only track (adaptive)
	}
	return true
}

func (f Format) size() int64 {
	if f.Filesize > 0 {
		return f.Filesize
	}
	return f.FilesizeApprox
}

var (
	ytdlpOnce sync.Once
	ytdlpCmd  []string // command prefix, e.g. ["yt-dlp"] or ["python","-m","yt_dlp"]
)

// ytdlpCommand finds a usable yt-dlp invocation: a yt-dlp binary, or a Python
// with the yt_dlp module (so it runs on a signed python.exe under SAC).
func ytdlpCommand() []string {
	ytdlpOnce.Do(func() {
		if p, err := exec.LookPath("yt-dlp"); err == nil {
			ytdlpCmd = []string{p}
			return
		}
		for _, py := range []string{"python", "python3", "py"} {
			p, err := exec.LookPath(py)
			if err != nil {
				continue
			}
			if exec.Command(p, "-m", "yt_dlp", "--version").Run() == nil {
				ytdlpCmd = []string{p, "-m", "yt_dlp"}
				return
			}
		}
	})
	return ytdlpCmd
}

func ffmpegLocation() string {
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return filepath.Dir(p)
	}
	return ""
}

// grab resolves a page URL to a title and a list of downloadable formats.
// It prefers yt-dlp (covers ~1800 sites incl. CN/KR/JP) and falls back to a
// lightweight HTML scan when yt-dlp is unavailable.
func grab(ctx context.Context, pageURL string) (title string, formats []Format, viaYtdlp bool, err error) {
	if yt := ytdlpCommand(); yt != nil {
		args := append([]string{}, yt[1:]...)
		args = append(args, "-J", "--no-warnings", "--no-playlist", pageURL)
		out, e := exec.CommandContext(ctx, yt[0], args...).Output()
		if e == nil {
			var info ytdlpInfo
			if json.Unmarshal(out, &info) == nil {
				fs := info.Formats
				if len(fs) == 0 && info.URL != "" {
					fs = []Format{{URL: info.URL, Ext: info.Ext, Protocol: info.Protocol, HTTPHeaders: info.HTTPHeaders}}
				}
				return info.Title, fs, true, nil
			}
		}
		// yt-dlp present but failed → fall through to native scan
	}
	t, fs, e := grabNative(ctx, pageURL)
	return t, fs, false, e
}

var (
	reSource = regexp.MustCompile(`(?i)<(?:source|video)[^>]+src=["']([^"']+)["']`)
	reOG     = regexp.MustCompile(`(?i)<meta[^>]+property=["']og:video(?::url|:secure_url)?["'][^>]+content=["']([^"']+)["']`)
	reMedia  = regexp.MustCompile(`(?i)https?://[^"'\s<>]+\.(?:mp4|webm|m3u8|mpd)(?:\?[^"'\s<>]*)?`)
	reTitle  = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
)

func grabNative(ctx context.Context, pageURL string) (string, []Format, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) segget")
	resp, err := newClient().Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	html := string(body)

	base, _ := url.Parse(pageURL)
	resolve := func(u string) string {
		if ref, e := url.Parse(strings.TrimSpace(u)); e == nil && base != nil {
			return base.ResolveReference(ref).String()
		}
		return u
	}
	seen := map[string]bool{}
	var fs []Format
	add := func(raw string) {
		u := resolve(raw)
		if u == "" || seen[u] {
			return
		}
		seen[u] = true
		ext := strings.TrimPrefix(strings.ToLower(path.Ext(path.Base(strings.SplitN(u, "?", 2)[0]))), ".")
		proto := "https"
		if ext == "m3u8" || ext == "mpd" {
			proto = "m3u8"
		}
		fs = append(fs, Format{URL: u, Ext: ext, Protocol: proto, Vcodec: "?", Acodec: "?", Note: "native-scan"})
	}
	for _, m := range reSource.FindAllStringSubmatch(html, -1) {
		add(m[1])
	}
	for _, m := range reOG.FindAllStringSubmatch(html, -1) {
		add(m[1])
	}
	for _, m := range reMedia.FindAllString(html, -1) {
		add(m)
	}
	title := "video"
	if m := reTitle.FindStringSubmatch(html); m != nil {
		title = strings.TrimSpace(m[1])
	}
	return title, fs, nil
}

// bestProgressive returns the highest-quality progressive format, or nil.
func bestProgressive(formats []Format) *Format {
	var cand []Format
	for _, f := range formats {
		if f.isProgressive() {
			cand = append(cand, f)
		}
	}
	// native-scan formats have unknown codecs ("?"): treat mp4/webm as progressive
	if len(cand) == 0 {
		for _, f := range formats {
			p := strings.ToLower(f.Protocol)
			if (p == "https" || p == "http") && (f.Ext == "mp4" || f.Ext == "webm") {
				cand = append(cand, f)
			}
		}
	}
	if len(cand) == 0 {
		return nil
	}
	sort.SliceStable(cand, func(i, j int) bool {
		if cand[i].Height != cand[j].Height {
			return cand[i].Height > cand[j].Height
		}
		return cand[i].Tbr > cand[j].Tbr
	})
	return &cand[0]
}

func findFormat(formats []Format, id string) *Format {
	for i := range formats {
		if formats[i].FormatID == id {
			return &formats[i]
		}
	}
	return nil
}

func formatTable(formats []Format) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%-14s %-5s %-16s %-6s %10s  %s\n", "id", "ext", "protocol", "res", "size", "note")
	for _, f := range formats {
		res := ""
		if f.Height > 0 {
			res = fmt.Sprintf("%dp", f.Height)
		}
		sz := ""
		if s := f.size(); s > 0 {
			sz = humanBytes(s)
		}
		tag := f.Note
		if f.isProgressive() {
			tag = "progressive " + tag
		} else if f.Vcodec == "none" {
			tag = "audio-only " + tag
		} else if f.Acodec == "none" {
			tag = "video-only " + tag
		}
		fmt.Fprintf(&b, "%-14s %-5s %-16s %-6s %10s  %s\n", f.FormatID, f.Ext, f.Protocol, res, sz, strings.TrimSpace(tag))
	}
	return b.String()
}

// PlaylistEntry is one video in a playlist/channel listing.
type PlaylistEntry struct {
	Index int
	ID    string
	Title string
	URL   string
}

type flatPlaylist struct {
	Type    string `json:"_type"`
	Title   string `json:"title"`
	Entries []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		URL   string `json:"url"`
	} `json:"entries"`
}

// grabPlaylist enumerates a playlist/channel URL without downloading (flat).
// isPlaylist is false for a plain single-video URL.
func grabPlaylist(ctx context.Context, pageURL string) (title string, entries []PlaylistEntry, isPlaylist bool, err error) {
	yt := ytdlpCommand()
	if yt == nil {
		return "", nil, false, fmt.Errorf("yt-dlp not found")
	}
	args := append([]string{}, yt[1:]...)
	args = append(args, "-J", "--flat-playlist", "--no-warnings", pageURL)
	out, e := exec.CommandContext(ctx, yt[0], args...).Output()
	if e != nil {
		return "", nil, false, e
	}
	var fp flatPlaylist
	if json.Unmarshal(out, &fp) != nil {
		return "", nil, false, fmt.Errorf("could not parse playlist info")
	}
	if len(fp.Entries) == 0 {
		return fp.Title, nil, false, nil // single video
	}
	for i, en := range fp.Entries {
		entries = append(entries, PlaylistEntry{Index: i + 1, ID: en.ID, Title: en.Title, URL: en.URL})
	}
	return fp.Title, entries, true, nil
}

// delegatePlaylist downloads every video of a playlist via yt-dlp, organized
// into a per-playlist folder.
func delegatePlaylist(ctx context.Context, pageURL, outDir, formatSel string, audioMP3 bool, conns int) error {
	yt := ytdlpCommand()
	if yt == nil {
		return fmt.Errorf("playlist download requires yt-dlp")
	}
	tmpl := "%(playlist_title)s/%(playlist_index)s - %(title)s.%(ext)s"
	if outDir != "" {
		tmpl = filepath.Join(outDir, tmpl)
	}
	args := append([]string{}, yt[1:]...)
	args = append(args, "--yes-playlist", "--ignore-errors")
	args = append(args, ytdlpDownloadArgs(formatSel, audioMP3, conns)...)
	args = append(args, "-o", tmpl, pageURL)
	cmd := exec.CommandContext(ctx, yt[0], args...)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func resLabel(f *Format) string {
	if f.Height > 0 {
		return fmt.Sprintf("%dp", f.Height)
	}
	return f.Ext
}

// runGrab resolves a video page and downloads it via yt-dlp, which reliably
// handles tokenized CDN URLs, signature challenges, throttling and remuxing for
// every supported site. (segget's own segmented engine is used for plain direct
// links via a normal, non-grab download.) -list only prints the formats.
func runGrab(ctx context.Context, pageURL, outName, fmtID, quality string, listOnly, playlist bool, conns int) error {
	if strings.TrimSpace(pageURL) == "" {
		return fmt.Errorf("no URL given")
	}
	if listOnly {
		// If it's a playlist/channel, list the videos; otherwise list formats.
		if ptitle, entries, isPl, e := grabPlaylist(ctx, pageURL); e == nil && isPl {
			fmt.Fprintf(os.Stderr, "playlist: %s   (%d videos)\n\n", ptitle, len(entries))
			for _, en := range entries {
				t := en.Title
				if len(t) > 55 {
					t = t[:55]
				}
				fmt.Printf("%3d  %-55s  %s\n", en.Index, t, en.URL)
			}
			return nil
		}
		title, formats, via, err := grab(ctx, pageURL)
		if err != nil {
			return err
		}
		if len(formats) == 0 {
			return fmt.Errorf("no downloadable media found at %s", pageURL)
		}
		src := "native scan"
		if via {
			src = "yt-dlp"
		}
		fmt.Fprintf(os.Stderr, "title : %s\nsource: %s   formats: %d\n\n", title, src, len(formats))
		fmt.Print(formatTable(formats))
		return nil
	}

	sel, audioMP3 := qualityToFormat(quality)
	if fmtID != "" {
		sel, audioMP3 = fmtID, false // explicit -f overrides quality
	}

	// Whole-playlist download.
	if playlist {
		fmt.Fprintf(os.Stderr, "grab playlist: downloading all videos via yt-dlp (-N %d, quality=%s)...\n", conns, orBest(quality))
		return delegatePlaylist(ctx, pageURL, outName, sel, audioMP3, conns)
	}

	out := outName
	if out == "" {
		out = "%(title)s.%(ext)s"
	}
	fmt.Fprintf(os.Stderr, "grab: downloading via yt-dlp (-N %d, quality=%s), merging with ffmpeg...\n", conns, orBest(quality))
	return delegateYtdlp(ctx, pageURL, out, sel, audioMP3, conns)
}

func orBest(q string) string {
	if strings.TrimSpace(q) == "" {
		return "best"
	}
	return q
}

func mapToHeader(m map[string]string) http.Header {
	h := http.Header{}
	for k, v := range m {
		h.Set(k, v)
	}
	return h
}

// delegateYtdlp hands an adaptive (HLS/DASH, or multi-track) download to yt-dlp,
// which fetches the segments and remuxes with ffmpeg. outTemplate may use
// yt-dlp output templates like '%(title)s.%(ext)s'.
// defaultFormatSel prefers an mp4 video + m4a audio pair (clean mp4 merge, no
// re-encode), then best progressive mp4, then anything.
const defaultFormatSel = "bv*[ext=mp4]+ba[ext=m4a]/b[ext=mp4]/bv*+ba/b"

// qualityToFormat maps a GUI/CLI quality label to a yt-dlp format selector and
// whether to extract audio as mp3.
func qualityToFormat(q string) (sel string, audioMP3 bool) {
	switch strings.ToLower(strings.TrimSpace(q)) {
	case "", "best":
		return "", false
	case "1080p":
		return "bv*[height<=1080]+ba/b[height<=1080]/bv*+ba/b", false
	case "720p":
		return "bv*[height<=720]+ba/b[height<=720]/bv*+ba/b", false
	case "480p":
		return "bv*[height<=480]+ba/b[height<=480]/bv*+ba/b", false
	case "360p":
		return "bv*[height<=360]+ba/b[height<=360]/bv*+ba/b", false
	case "audio", "audio (mp3)", "mp3":
		return "ba/b", true
	}
	return "", false
}

// ytdlpDownloadArgs builds the common format/merge/ffmpeg args.
func ytdlpDownloadArgs(formatSel string, audioMP3 bool, conns int) []string {
	if formatSel == "" {
		formatSel = defaultFormatSel
	}
	if conns < 1 {
		conns = 1
	}
	a := []string{"--newline", "-N", strconv.Itoa(conns), "-f", formatSel}
	if audioMP3 {
		a = append(a, "-x", "--audio-format", "mp3")
	} else {
		a = append(a, "--merge-output-format", "mp4")
	}
	if ff := ffmpegLocation(); ff != "" {
		a = append(a, "--ffmpeg-location", ff)
	}
	return a
}

func delegateYtdlp(ctx context.Context, pageURL, outTemplate, formatSel string, audioMP3 bool, conns int) error {
	yt := ytdlpCommand()
	if yt == nil {
		return fmt.Errorf("video download requires yt-dlp, which was not found")
	}
	args := append([]string{}, yt[1:]...)
	args = append(args, "--no-playlist")
	args = append(args, ytdlpDownloadArgs(formatSel, audioMP3, conns)...)
	args = append(args, "-o", outTemplate, pageURL)
	cmd := exec.CommandContext(ctx, yt[0], args...)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// sanitizeName makes a safe filename from a video title.
func sanitizeName(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|', '\n', '\r', '\t':
			return '_'
		}
		return r
	}, s)
	if len(s) > 120 {
		s = s[:120]
	}
	if s == "" {
		return "video"
	}
	return s
}

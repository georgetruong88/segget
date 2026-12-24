// segget — a segmented (multi-connection) HTTP/HTTPS download accelerator.
//
// Original, clean-room implementation of the parallel-download technique:
// split a file into byte ranges, fetch each over its own connection, and
// dynamically re-split the largest remaining range when a connection finishes
// early. Supports custom auth headers, mirror URLs, and a built-in web GUI.
// Standard library only.
package main

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// parseRate turns "2M", "500K", "1g", "1048576" into bytes/second (K/M/G = 1024-based).
// Empty or "0" means unlimited.
func parseRate(s string) (int64, error) {
	s = strings.TrimSpace(strings.ToUpper(s))
	if s == "" || s == "0" {
		return 0, nil
	}
	s = strings.TrimSuffix(s, "B")
	mult := int64(1)
	switch {
	case strings.HasSuffix(s, "K"):
		mult, s = 1024, s[:len(s)-1]
	case strings.HasSuffix(s, "M"):
		mult, s = 1<<20, s[:len(s)-1]
	case strings.HasSuffix(s, "G"):
		mult, s = 1<<30, s[:len(s)-1]
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || f < 0 {
		return 0, fmt.Errorf("invalid rate (use e.g. 2M, 500K)")
	}
	return int64(f * float64(mult)), nil
}

// parseChecksum accepts "algo:hex" (sha256/sha1/md5) or a bare hex digest whose
// algorithm is inferred from its length. Returns ("","",nil) for empty input.
func parseChecksum(s string) (algo, want string, err error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", "", nil
	}
	if i := strings.IndexByte(s, ':'); i > 0 {
		algo = strings.ToLower(strings.TrimSpace(s[:i]))
		want = strings.ToLower(strings.TrimSpace(s[i+1:]))
	} else {
		want = strings.ToLower(s)
		switch len(want) {
		case 64:
			algo = "sha256"
		case 40:
			algo = "sha1"
		case 32:
			algo = "md5"
		default:
			return "", "", fmt.Errorf("cannot infer algorithm from length %d; use algo:hex", len(want))
		}
	}
	if _, e := hex.DecodeString(want); e != nil {
		return "", "", fmt.Errorf("checksum is not valid hex")
	}
	if _, ok := hashAlgo(algo); !ok {
		return "", "", fmt.Errorf("unsupported algorithm %q (use sha256, sha1, or md5)", algo)
	}
	return algo, want, nil
}

// strSlice collects a repeatable flag (e.g. -H "A: b" -H "C: d").
type strSlice []string

func (s *strSlice) String() string  { return strings.Join(*s, ", ") }
func (s *strSlice) Set(v string) error { *s = append(*s, v); return nil }

func buildHeader(raw []string, referer, cookie, user, pass string) http.Header {
	h := http.Header{}
	for _, item := range raw {
		if i := strings.IndexByte(item, ':'); i > 0 {
			h.Add(strings.TrimSpace(item[:i]), strings.TrimSpace(item[i+1:]))
		}
	}
	if referer != "" {
		h.Set("Referer", referer)
	}
	if cookie != "" {
		h.Set("Cookie", cookie)
	}
	if user != "" || pass != "" {
		h.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(user+":"+pass)))
	}
	return h
}

func main() {
	var (
		out      = flag.String("o", "", "output file (default: inferred from URL)")
		conns    = flag.Int("c", 8, "max parallel connections (1..32)")
		minChunk = flag.Int64("min", 1<<20, "min bytes before a range is worth splitting")
		referer  = flag.String("referer", "", "Referer header")
		cookie   = flag.String("cookie", "", "Cookie header")
		user     = flag.String("user", "", "HTTP basic auth username")
		pass     = flag.String("password", "", "HTTP basic auth password")
		app      = flag.Bool("app", false, "open the native desktop GUI window (Windows)")
		gui      = flag.Bool("gui", false, "start the web dashboard instead of a CLI download")
		addr     = flag.String("addr", "127.0.0.1:8777", "GUI listen address")
		checksum = flag.String("checksum", "", "verify output against 'algo:hex' (sha256/sha1/md5) or bare hex")
		limit    = flag.String("limit", "", "max total download rate, e.g. 2M or 500K (default unlimited)")
		grab     = flag.Bool("grab", false, "treat the URL as a video page: resolve media via yt-dlp and download")
		list     = flag.Bool("list", false, "with -grab: list formats (single video) or videos (playlist) and exit")
		playlist = flag.Bool("playlist", false, "with -grab: download the entire playlist/channel")
		fmtID    = flag.String("f", "", "with -grab: pick a specific format id (see -list)")
		quality  = flag.String("quality", "", "with -grab: best|1080p|720p|480p|360p|audio (default best)")
		headers  strSlice
	)
	flag.Var(&headers, "H", "extra request header 'Name: value' (repeatable)")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage:\n")
		fmt.Fprintf(os.Stderr, "  segget [opts] <url> [mirror-url ...]   # download (extra URLs = mirrors of same file)\n")
		fmt.Fprintf(os.Stderr, "  segget -gui [-addr host:port]          # web dashboard\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	if *conns < 1 {
		*conns = 1
	}
	if *conns > 32 {
		*conns = 32
	}
	header := buildHeader(headers, *referer, *cookie, *user, *pass)

	sumAlgo, sumWant, err := parseChecksum(*checksum)
	if err != nil {
		fmt.Fprintf(os.Stderr, "bad -checksum: %v\n", err)
		os.Exit(2)
	}
	rate, err := parseRate(*limit)
	if err != nil {
		fmt.Fprintf(os.Stderr, "bad -limit: %v\n", err)
		os.Exit(2)
	}

	if *gui {
		if err := serveGUI(*addr, header, *conns, *minChunk, newRateLimiter(rate)); err != nil {
			fmt.Fprintf(os.Stderr, "gui error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// Native desktop window: explicit -app, or double-click (no args).
	if *app || flag.NArg() == 0 {
		m := newManager(header, newRateLimiter(rate))
		if err := launchApp(m, *conns, *minChunk); err != nil {
			if *app {
				fmt.Fprintf(os.Stderr, "%v\n", err)
				os.Exit(1)
			}
			flag.Usage()
			os.Exit(2)
		}
		return
	}

	// Video-page grab: resolve direct media, then accelerate (progressive) or
	// delegate to yt-dlp (adaptive HLS/DASH).
	if *grab {
		if err := runGrab(context.Background(), flag.Arg(0), *out, *fmtID, *quality, *list, *playlist, *conns); err != nil {
			fmt.Fprintf(os.Stderr, "grab error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	d := &Downloader{
		urls:     flag.Args(), // 1st is primary; rest are mirrors of the same file
		out:      *out,
		maxConns: *conns,
		minChunk: *minChunk,
		header:   header,
		sumAlgo:  sumAlgo,
		sumWant:  sumWant,
		limiter:  newRateLimiter(rate),
		client:   newClient(),
	}
	start := time.Now()
	if err := d.Run(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	elapsed := time.Since(start)
	fmt.Fprintf(os.Stderr, "done: %s in %s (avg %s/s)\n",
		humanBytes(d.downloaded), elapsed.Round(time.Millisecond),
		humanBytes(int64(float64(d.downloaded)/elapsed.Seconds())))
}

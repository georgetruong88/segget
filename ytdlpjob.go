package main

import (
	"bufio"
	"context"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// ytdlpJob represents an adaptive (HLS/DASH) download delegated to yt-dlp,
// surfaced to the GUI with parsed progress. It satisfies the statJob interface.
type ytdlpJob struct {
	url string

	mu         sync.Mutex
	out        string
	size       int64
	downloaded int64
	status     string
	errStr     string
}

func (j *ytdlpJob) Stat() Stat {
	j.mu.Lock()
	defer j.mu.Unlock()
	return Stat{
		Out: j.out, URL: j.url, Mirrors: 1,
		Size: j.size, Downloaded: j.downloaded,
		Active: 0, Status: j.status, Err: j.errStr,
	}
}

func (j *ytdlpJob) set(f func()) { j.mu.Lock(); f(); j.mu.Unlock() }

var (
	reDlPct  = regexp.MustCompile(`(?i)\[download\]\s+([\d.]+)%\s+of\s+~?\s*([\d.]+\s*[KMGT]?i?B)`)
	reDlDest = regexp.MustCompile(`(?i)\[download\]\s+Destination:\s+(.+)$`)
	reSize2  = regexp.MustCompile(`([\d.]+)\s*([KMGT]?)i?B`)
)

func parseHumanSize(s string) int64 {
	m := reSize2.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	f, _ := strconv.ParseFloat(m[1], 64)
	mult := 1.0
	switch m[2] {
	case "K":
		mult = 1 << 10
	case "M":
		mult = 1 << 20
	case "G":
		mult = 1 << 30
	case "T":
		mult = 1 << 40
	}
	return int64(f * mult)
}

func (j *ytdlpJob) run(ctx context.Context, outTemplate, formatSel string, audioMP3 bool, conns int) {
	j.set(func() { j.status = "running" })
	yt := ytdlpCommand()
	if yt == nil {
		j.set(func() { j.status = "error"; j.errStr = "yt-dlp not available" })
		return
	}
	args := append([]string{}, yt[1:]...)
	args = append(args, "--no-playlist")
	args = append(args, ytdlpDownloadArgs(formatSel, audioMP3, conns)...)
	args = append(args, "-o", outTemplate, j.url)

	cmd := exec.CommandContext(ctx, yt[0], args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		j.set(func() { j.status = "error"; j.errStr = err.Error() })
		return
	}
	cmd.Stderr = cmd.Stdout // merge so progress + errors share the pipe
	if err := cmd.Start(); err != nil {
		j.set(func() { j.status = "error"; j.errStr = err.Error() })
		return
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if m := reDlDest.FindStringSubmatch(line); m != nil {
			name := strings.TrimSpace(m[1])
			j.set(func() { j.out = name })
		}
		if m := reDlPct.FindStringSubmatch(line); m != nil {
			pct, _ := strconv.ParseFloat(m[1], 64)
			total := parseHumanSize(m[2])
			j.set(func() {
				if total > 0 {
					j.size = total
					j.downloaded = int64(pct / 100 * float64(total))
				}
			})
		}
	}
	if err := cmd.Wait(); err != nil {
		j.set(func() { j.status = "error"; j.errStr = "yt-dlp: " + err.Error() })
		return
	}
	j.set(func() {
		j.status = "done"
		if j.size > 0 {
			j.downloaded = j.size
		}
	})
}

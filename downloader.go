package main

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const userAgent = "segget/1.1 (+https://example.invalid/segget)"

// download status
const (
	statQueued int32 = iota
	statRunning
	statDone
	statError
)

func statusName(s int32) string {
	switch s {
	case statQueued:
		return "queued"
	case statRunning:
		return "running"
	case statDone:
		return "done"
	case statError:
		return "error"
	}
	return "?"
}

// Segment is one contiguous byte range owned by a single connection.
// Cur advances as its worker writes; End may be reduced by the splitter
// (never increased), so a worker re-reads End every buffer to know when to stop.
type Segment struct {
	ID    int
	Start int64 // original start (kept for the resume sidecar)
	Cur   int64 // next byte to fetch — atomic
	End   int64 // exclusive end — atomic (shrinks on split)
}

func (s *Segment) cur() int64 { return atomic.LoadInt64(&s.Cur) }
func (s *Segment) end() int64 { return atomic.LoadInt64(&s.End) }
func (s *Segment) remaining() int64 {
	if r := s.end() - s.cur(); r > 0 {
		return r
	}
	return 0
}

type Downloader struct {
	urls     []string // one or more mirrors of the SAME file
	out      string
	maxConns int
	minChunk int64
	header   http.Header
	quiet    bool // suppress console output (GUI mode)
	client   *http.Client

	sumAlgo string // "", "sha256", "sha1", "md5"
	sumWant string // expected hex digest (lowercase)

	limiter *rateLimiter // nil = unlimited; shared across all this file's workers

	verifying int32  // atomic: 1 while hashing
	verifyStr string // "", "ok", "bad" — guarded by errMu

	file *os.File
	size int64

	mu     sync.Mutex
	segs   []*Segment
	nextID int

	downloaded int64 // atomic
	active     int32 // atomic
	status     int32 // atomic

	errMu   sync.Mutex
	errStr  string
	startAt time.Time
}

// rateLimiter is a simple token bucket (bytes). A single instance shared by all
// workers caps the aggregate download rate. nil means unlimited.
type rateLimiter struct {
	mu     sync.Mutex
	rate   float64 // bytes per second
	burst  float64 // bucket capacity
	tokens float64
	last   time.Time
}

func newRateLimiter(bytesPerSec int64) *rateLimiter {
	if bytesPerSec <= 0 {
		return nil
	}
	// burst must be >= the largest single read (64 KiB) so WaitN can't deadlock.
	burst := float64(bytesPerSec)
	if burst < 64*1024 {
		burst = 64 * 1024
	}
	return &rateLimiter{rate: float64(bytesPerSec), burst: burst, tokens: burst}
}

// WaitN blocks until n byte-tokens are available, then consumes them.
func (r *rateLimiter) WaitN(ctx context.Context, n int) error {
	if r == nil || n <= 0 {
		return nil
	}
	for {
		r.mu.Lock()
		now := time.Now()
		if r.last.IsZero() {
			r.last = now
		}
		r.tokens += now.Sub(r.last).Seconds() * r.rate
		if r.tokens > r.burst {
			r.tokens = r.burst
		}
		r.last = now
		if r.tokens >= float64(n) {
			r.tokens -= float64(n)
			r.mu.Unlock()
			return nil
		}
		wait := time.Duration((float64(n) - r.tokens) / r.rate * float64(time.Second))
		r.mu.Unlock()
		if wait < time.Millisecond {
			wait = time.Millisecond
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
}

// hashAlgo returns a fresh hash for a supported algorithm name.
func hashAlgo(algo string) (hash.Hash, bool) {
	switch algo {
	case "sha256":
		return sha256.New(), true
	case "sha1":
		return sha1.New(), true
	case "md5":
		return md5.New(), true
	}
	return nil, false
}

func (d *Downloader) setVerify(s string) {
	d.errMu.Lock()
	d.verifyStr = s
	d.errMu.Unlock()
}

// verifyFile hashes the completed output and compares to the expected digest.
// Segments land out of order via WriteAt, so we hash the finished file in one
// sequential pass rather than streaming during download.
func (d *Downloader) verifyFile() error {
	if d.sumWant == "" {
		return nil
	}
	h, ok := hashAlgo(d.sumAlgo)
	if !ok {
		return fmt.Errorf("unsupported checksum algorithm %q", d.sumAlgo)
	}
	atomic.StoreInt32(&d.verifying, 1)
	defer atomic.StoreInt32(&d.verifying, 0)
	d.logf("\nverifying %s...\n", d.sumAlgo)
	f, err := os.Open(d.out)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, d.sumWant) {
		d.setVerify("bad")
		return fmt.Errorf("%s mismatch:\n  want %s\n  got  %s", d.sumAlgo, d.sumWant, got)
	}
	d.setVerify("ok")
	d.logf("%s OK: %s\n", d.sumAlgo, got)
	return nil
}

func newClient() *http.Client {
	return &http.Client{
		Timeout: 0,
		Transport: &http.Transport{
			MaxIdleConns:        64,
			MaxIdleConnsPerHost: 64,
		},
	}
}

func (d *Downloader) setErr(e error) {
	d.errMu.Lock()
	d.errStr = e.Error()
	d.errMu.Unlock()
	atomic.StoreInt32(&d.status, statError)
}

// urlFor spreads segments across mirrors and rotates on retry (failover).
func (d *Downloader) urlFor(segID, try int) string {
	return d.urls[((segID + try) % len(d.urls) + len(d.urls)) % len(d.urls)]
}

func (d *Downloader) newRequest(ctx context.Context, url string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	for k, vs := range d.header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", userAgent)
	}
	return req, nil
}

// splitLargest: find the in-flight segment with the most bytes left; if that
// remainder is >= 2x the minimum chunk, cut it in half and return the tail.
func (d *Downloader) splitLargest() *Segment {
	d.mu.Lock()
	defer d.mu.Unlock()
	var best *Segment
	var bestRem int64
	for _, s := range d.segs {
		if r := s.remaining(); r > bestRem {
			best, bestRem = s, r
		}
	}
	if best == nil || bestRem < 2*d.minChunk {
		return nil
	}
	cur, end := best.cur(), best.end()
	mid := cur + (end-cur)/2
	atomic.StoreInt64(&best.End, mid)
	ns := &Segment{ID: d.nextID, Start: mid, Cur: mid, End: end}
	d.nextID++
	d.segs = append(d.segs, ns)
	return ns
}

func (d *Downloader) worker(ctx context.Context, seg *Segment, wg *sync.WaitGroup, errc chan<- error) {
	defer wg.Done()
	atomic.AddInt32(&d.active, 1)
	defer atomic.AddInt32(&d.active, -1)
	for seg != nil {
		if err := d.fetchSegment(ctx, seg); err != nil {
			select {
			case errc <- err:
			default:
			}
			return
		}
		seg = d.splitLargest()
	}
}

func (d *Downloader) fetchSegment(ctx context.Context, seg *Segment) error {
	const maxTries = 6
	buf := make([]byte, 64*1024)
	for tries := 0; ; {
		start, end := seg.cur(), seg.end()
		if start >= end {
			return nil
		}
		url := d.urlFor(seg.ID, tries)
		err := d.streamRange(ctx, seg, url, start, end, buf)
		if err == nil || seg.cur() >= seg.end() {
			return nil
		}
		tries++
		if tries >= maxTries || ctx.Err() != nil {
			return fmt.Errorf("segment %d: %w", seg.ID, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(tries) * 400 * time.Millisecond):
		}
	}
}

func (d *Downloader) streamRange(ctx context.Context, seg *Segment, url string, start, end int64, buf []byte) error {
	req, err := d.newRequest(ctx, url)
	if err != nil {
		return err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end-1))
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %s", resp.Status)
	}
	pos := start
	for {
		lim := seg.end()
		if pos >= lim {
			return nil
		}
		want := int64(len(buf))
		if lim-pos < want {
			want = lim - pos
		}
		n, rerr := resp.Body.Read(buf[:want])
		if n > 0 {
			if _, werr := d.file.WriteAt(buf[:n], pos); werr != nil {
				return werr
			}
			pos += int64(n)
			atomic.StoreInt64(&seg.Cur, pos)
			atomic.AddInt64(&d.downloaded, int64(n))
			if err := d.limiter.WaitN(ctx, n); err != nil {
				return err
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

type probeResult struct {
	size     int64
	rangesOK bool
	name     string
}

func (d *Downloader) probe(ctx context.Context) (probeResult, error) {
	var lastErr error
	for _, url := range d.urls {
		req, err := d.newRequest(ctx, url)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("Range", "bytes=0-0")
		resp, err := d.client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		io.Copy(io.Discard, io.LimitReader(resp.Body, 1))
		pr := probeResult{name: nameFromResponse(url, resp)}
		if resp.StatusCode == http.StatusPartialContent {
			pr.rangesOK = true
			if cr := resp.Header.Get("Content-Range"); cr != "" {
				if i := strings.LastIndex(cr, "/"); i >= 0 {
					if total, e := strconv.ParseInt(strings.TrimSpace(cr[i+1:]), 10, 64); e == nil {
						pr.size = total
					}
				}
			}
		} else if resp.StatusCode == http.StatusOK {
			pr.size = resp.ContentLength
		} else {
			resp.Body.Close()
			lastErr = fmt.Errorf("probe status %s", resp.Status)
			continue
		}
		resp.Body.Close()
		return pr, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no usable mirror")
	}
	return probeResult{}, lastErr
}

// urlBaseName derives a provisional filename from a URL without a request.
func urlBaseName(u string) string {
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	u = strings.TrimRight(u, "/")
	if i := strings.LastIndexByte(u, '/'); i >= 0 {
		u = u[i+1:]
	}
	if u == "" {
		return "download.bin"
	}
	return u
}

func nameFromResponse(rawURL string, resp *http.Response) string {
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if i := strings.Index(strings.ToLower(cd), "filename="); i >= 0 {
			name := strings.Trim(cd[i+9:], "\"' ")
			if j := strings.IndexByte(name, ';'); j >= 0 {
				name = name[:j]
			}
			if name = strings.TrimSpace(name); name != "" {
				return filepath.Base(name)
			}
		}
	}
	u := rawURL
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	if b := filepath.Base(u); b != "" && b != "/" && b != "." {
		return b
	}
	return "download.bin"
}

type sidecar struct {
	URLs     []string   `json:"urls"`
	Size     int64      `json:"size"`
	Segments []*Segment `json:"segments"`
}

func (d *Downloader) sidecarPath() string { return d.out + ".segget" }

func (d *Downloader) saveSidecar() {
	d.mu.Lock()
	sc := sidecar{URLs: d.urls, Size: d.size, Segments: d.segs}
	b, err := json.Marshal(sc)
	d.mu.Unlock()
	if err == nil {
		tmp := d.sidecarPath() + ".tmp"
		if os.WriteFile(tmp, b, 0o644) == nil {
			os.Rename(tmp, d.sidecarPath())
		}
	}
}

func (d *Downloader) loadSidecar() bool {
	b, err := os.ReadFile(d.sidecarPath())
	if err != nil {
		return false
	}
	var sc sidecar
	if json.Unmarshal(b, &sc) != nil || sc.Size != d.size || len(sc.Segments) == 0 {
		return false
	}
	var done int64
	for _, s := range sc.Segments {
		done += s.Cur - s.Start
		if s.ID >= d.nextID {
			d.nextID = s.ID + 1
		}
	}
	d.segs = sc.Segments
	atomic.StoreInt64(&d.downloaded, done)
	return true
}

func (d *Downloader) initialSegments() {
	n := int64(d.maxConns)
	if max := d.size / d.minChunk; max < n {
		n = max
	}
	if n < 1 {
		n = 1
	}
	per := d.size / n
	var start int64
	for i := int64(0); i < n; i++ {
		end := start + per
		if i == n-1 {
			end = d.size
		}
		d.segs = append(d.segs, &Segment{ID: d.nextID, Start: start, Cur: start, End: end})
		d.nextID++
		start = end
	}
}

// Stat is a snapshot for the GUI / status reporting.
type Stat struct {
	Out        string `json:"out"`
	URL        string `json:"url"`
	Mirrors    int    `json:"mirrors"`
	Size       int64  `json:"size"`
	Downloaded int64  `json:"downloaded"`
	Active     int    `json:"active"`
	Status     string `json:"status"`
	Err        string `json:"err"`
	Verify     string `json:"verify"` // "", "verifying", "ok", "bad"
}

func (d *Downloader) Stat() Stat {
	d.errMu.Lock()
	es, vs := d.errStr, d.verifyStr
	d.errMu.Unlock()
	if atomic.LoadInt32(&d.verifying) == 1 {
		vs = "verifying"
	}
	return Stat{
		Out:        d.out,
		URL:        d.urls[0],
		Mirrors:    len(d.urls),
		Size:       atomic.LoadInt64(&d.size),
		Downloaded: atomic.LoadInt64(&d.downloaded),
		Active:     int(atomic.LoadInt32(&d.active)),
		Status:     statusName(atomic.LoadInt32(&d.status)),
		Err:        es,
		Verify:     vs,
	}
}

func (d *Downloader) logf(format string, a ...any) {
	if !d.quiet {
		fmt.Fprintf(os.Stderr, format, a...)
	}
}

func (d *Downloader) Run(ctx context.Context) error {
	d.startAt = time.Now()
	atomic.StoreInt32(&d.status, statRunning)
	if d.client == nil {
		d.client = newClient()
	}
	pr, err := d.probe(ctx)
	if err != nil {
		d.setErr(err)
		return err
	}
	atomic.StoreInt64(&d.size, pr.size)
	if d.out == "" {
		d.out = pr.name
	}

	if d.size <= 0 || !pr.rangesOK {
		d.logf("ranges unsupported or size unknown — single connection\n")
		if err := d.singleStream(ctx); err != nil {
			d.setErr(err)
			return err
		}
		if err := d.verifyFile(); err != nil {
			d.setErr(err)
			return err
		}
		atomic.StoreInt32(&d.status, statDone)
		return nil
	}

	f, err := os.OpenFile(d.out, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		d.setErr(err)
		return err
	}
	d.file = f
	defer f.Close()
	if err := f.Truncate(d.size); err != nil {
		d.setErr(err)
		return err
	}

	resumed := d.loadSidecar()
	if !resumed {
		d.initialSegments()
	}
	d.logf("%s -> %s  (%s, %d connections, %d mirror(s)%s)\n",
		d.urls[0], d.out, humanBytes(d.size), d.maxConns, len(d.urls),
		map[bool]string{true: ", resumed"}[resumed])

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	if !d.quiet {
		go d.progressLoop(ctx, done)
	}
	saveStop := make(chan struct{})
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-saveStop:
				return
			case <-t.C:
				d.saveSidecar()
			}
		}
	}()

	var wg sync.WaitGroup
	errc := make(chan error, d.maxConns)
	d.mu.Lock()
	initial := append([]*Segment(nil), d.segs...)
	d.mu.Unlock()
	for _, s := range initial {
		if s.remaining() <= 0 {
			continue
		}
		wg.Add(1)
		go d.worker(ctx, s, &wg, errc)
	}
	wg.Wait()
	close(saveStop)
	if !d.quiet {
		close(done)
	}

	select {
	case err := <-errc:
		d.setErr(err)
		return err
	default:
	}
	if atomic.LoadInt64(&d.downloaded) < d.size {
		err := fmt.Errorf("incomplete: %d/%d bytes", d.downloaded, d.size)
		d.setErr(err)
		return err
	}
	d.file.Sync() // flush all WriteAt segments before hashing
	if err := d.verifyFile(); err != nil {
		d.setErr(err)
		return err // leave file + sidecar so the corrupt result is visible
	}
	os.Remove(d.sidecarPath())
	atomic.StoreInt32(&d.status, statDone)
	return nil
}

func (d *Downloader) singleStream(ctx context.Context) error {
	f, err := os.OpenFile(d.out, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	req, err := d.newRequest(ctx, d.urls[0])
	if err != nil {
		return err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	n, err := io.Copy(f, resp.Body)
	atomic.StoreInt64(&d.downloaded, n)
	return err
}

func (d *Downloader) progressLoop(ctx context.Context, done <-chan struct{}) {
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	last := atomic.LoadInt64(&d.downloaded)
	lastT := time.Now()
	for {
		select {
		case <-done:
			d.printProgress(0)
			fmt.Fprintln(os.Stderr)
			return
		case <-ctx.Done():
			return
		case now := <-t.C:
			cur := atomic.LoadInt64(&d.downloaded)
			dt := now.Sub(lastT).Seconds()
			var speed float64
			if dt > 0 {
				speed = float64(cur-last) / dt
			}
			last, lastT = cur, now
			d.printProgress(speed)
		}
	}
}

func (d *Downloader) printProgress(speed float64) {
	cur := atomic.LoadInt64(&d.downloaded)
	pct := 0.0
	if d.size > 0 {
		pct = float64(cur) / float64(d.size) * 100
	}
	fmt.Fprintf(os.Stderr, "\r%6.2f%%  %s / %s  %s/s  conns:%d   ",
		pct, humanBytes(cur), humanBytes(d.size), humanBytes(int64(speed)),
		atomic.LoadInt32(&d.active))
}

func humanBytes(n int64) string {
	const u = "KMGT"
	if n < 1024 {
		return fmt.Sprintf("%dB", n)
	}
	v := float64(n)
	i := -1
	for v >= 1024 && i < len(u)-1 {
		v /= 1024
		i++
	}
	return fmt.Sprintf("%.1f%ciB", v, u[i])
}

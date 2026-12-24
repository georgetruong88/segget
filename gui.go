package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// statJob is anything the dashboard can display: an accelerated Downloader or a
// delegated yt-dlp (adaptive) job.
type statJob interface{ Stat() Stat }

// Manager tracks GUI-launched downloads.
type Manager struct {
	mu      sync.Mutex
	jobs    []statJob
	header  http.Header   // base headers applied to every job
	limiter *rateLimiter  // shared total-rate cap across all jobs (nil = unlimited)
	ytSem   chan struct{} // caps concurrent yt-dlp processes (playlist fan-out)

	ctx    context.Context    // root context for all jobs (cancel = stop all)
	cancel context.CancelFunc
	dir    string // last-used output directory (for "Open folder")
}

func newManager(header http.Header, lim *rateLimiter) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{header: header, limiter: lim, ytSem: make(chan struct{}, 3), ctx: ctx, cancel: cancel}
}

// jobCtx returns the current root context (jobs derive their cancellation from it).
func (m *Manager) jobCtx() context.Context {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ctx
}

// stopAll cancels every running download and arms a fresh context for new ones.
func (m *Manager) stopAll() {
	m.mu.Lock()
	old := m.cancel
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.mu.Unlock()
	if old != nil {
		old()
	}
}

func (m *Manager) lastDir() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.dir
}

func (m *Manager) append(j statJob) {
	m.mu.Lock()
	m.jobs = append(m.jobs, j)
	m.mu.Unlock()
}

// runYtJob runs a delegated yt-dlp job under the concurrency cap.
func (m *Manager) runYtJob(j *ytdlpJob, tmpl, sel string, audioMP3 bool, conns int) {
	if m.ytSem != nil {
		m.ytSem <- struct{}{}
		defer func() { <-m.ytSem }()
	}
	j.run(m.jobCtx(), tmpl, sel, audioMP3, conns)
}

func (m *Manager) add(urls []string, out string, conns int, minChunk int64, sumAlgo, sumWant string) {
	d := &Downloader{
		urls:     urls,
		out:      out,
		maxConns: conns,
		minChunk: minChunk,
		header:   m.header,
		sumAlgo:  sumAlgo,
		sumWant:  sumWant,
		limiter:  m.limiter,
		quiet:    true,
		client:   newClient(),
	}
	m.append(d)
	go d.Run(m.jobCtx())
}

// grabAndAdd downloads a video page via yt-dlp (reliable for every supported
// site, incl. tokenized/adaptive streams) and surfaces it as a job. dir is an
// optional output directory ("" = process working dir); the filename comes from
// the resolved video title.
func (m *Manager) grabAndAdd(page, dir, quality string, conns int) {
	if dir != "" {
		m.mu.Lock()
		m.dir = dir
		m.mu.Unlock()
	}
	sel, audioMP3 := qualityToFormat(quality)
	go func() {
		ctx := m.jobCtx()
		// Playlist/channel? fan out into one job per video.
		if ptitle, entries, isPl, err := grabPlaylist(ctx, page); err == nil && isPl && len(entries) > 0 {
			folder := dir
			if ptitle != "" {
				if folder == "" {
					folder = sanitizeName(ptitle)
				} else {
					folder = filepath.Join(folder, sanitizeName(ptitle))
				}
			}
			for _, en := range entries {
				tmpl := "%(title)s.%(ext)s"
				if folder != "" {
					tmpl = filepath.Join(folder, tmpl)
				}
				j := &ytdlpJob{url: en.URL, out: sanitizeName(en.Title), status: "queued"}
				m.append(j)
				go m.runYtJob(j, tmpl, sel, audioMP3, conns)
			}
			return
		}
		// single video
		tmpl := "%(title)s.%(ext)s"
		if dir != "" {
			tmpl = filepath.Join(dir, tmpl)
		}
		j := &ytdlpJob{url: page, out: "(resolving…)", status: "queued"}
		m.append(j)
		m.runYtJob(j, tmpl, sel, audioMP3, conns)
	}()
}

func (m *Manager) stats() []Stat {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Stat, 0, len(m.jobs))
	for _, d := range m.jobs {
		out = append(out, d.Stat())
	}
	return out
}

func serveGUI(addr string, header http.Header, defConns int, defMin int64, limiter *rateLimiter) error {
	m := newManager(header, limiter)
	mux := http.NewServeMux()

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, guiHTML)
	})

	mux.HandleFunc("/api/list", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(m.stats())
	})

	mux.HandleFunc("/api/add", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		r.ParseForm()
		var urls []string
		for _, line := range strings.Fields(r.FormValue("urls")) {
			if line = strings.TrimSpace(line); line != "" {
				urls = append(urls, line)
			}
		}
		if len(urls) == 0 {
			http.Error(w, "no urls", http.StatusBadRequest)
			return
		}
		conns := defConns
		if c, err := strconv.Atoi(r.FormValue("conns")); err == nil && c >= 1 && c <= 32 {
			conns = c
		}
		out := strings.TrimSpace(r.FormValue("out"))
		if r.FormValue("grab") == "1" {
			m.grabAndAdd(urls[0], out, r.FormValue("quality"), conns)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		sumAlgo, sumWant, err := parseChecksum(r.FormValue("checksum"))
		if err != nil {
			http.Error(w, "bad checksum: "+err.Error(), http.StatusBadRequest)
			return
		}
		m.add(urls, out, conns, defMin, sumAlgo, sumWant)
		w.WriteHeader(http.StatusNoContent)
	})

	fmt.Printf("segget GUI listening on http://%s\n", addr)
	return http.ListenAndServe(addr, mux)
}

const guiHTML = `<!doctype html>
<html><head><meta charset="utf-8"><title>segget</title>
<style>
 body{font:14px/1.5 system-ui,sans-serif;margin:0;background:#0f1115;color:#e6e6e6}
 header{padding:14px 20px;background:#161a22;border-bottom:1px solid #262c38}
 h1{margin:0;font-size:18px;font-weight:600} h1 span{color:#5ab0ff}
 main{padding:20px;max-width:980px;margin:0 auto}
 form{display:grid;gap:8px;background:#161a22;padding:16px;border-radius:10px;border:1px solid #262c38}
 textarea,input,select{background:#0f1115;color:#e6e6e6;border:1px solid #2c3444;border-radius:6px;padding:8px;font:13px monospace}
 .row{display:flex;gap:10px} .row>*{flex:1}
 button{background:#2563eb;color:#fff;border:0;border-radius:6px;padding:9px 14px;font-weight:600;cursor:pointer}
 button:hover{background:#1d4ed8}
 table{width:100%;border-collapse:collapse;margin-top:20px}
 th,td{text-align:left;padding:8px 10px;border-bottom:1px solid #222834;font-size:13px}
 th{color:#8aa0bd;font-weight:600}
 .bar{height:8px;background:#222834;border-radius:5px;overflow:hidden}
 .bar>i{display:block;height:100%;background:linear-gradient(90deg,#2563eb,#5ab0ff)}
 .st-done{color:#36d399}.st-error{color:#f87272}.st-running{color:#5ab0ff}.st-queued{color:#8aa0bd}
 .v-ok{color:#36d399;font-weight:600}.v-bad{color:#f87272;font-weight:600}.v-verifying{color:#fbbf24}
 small{color:#8aa0bd}
</style></head><body>
<header><h1>seg<span>get</span> &mdash; download dashboard</h1></header>
<main>
 <form id="f">
   <label><small>URL(s) — multiple = mirrors of the same file (space/newline separated)</small>
   <textarea name="urls" rows="2" placeholder="https://host/file.iso  https://mirror2/file.iso"></textarea></label>
   <div class="row">
     <label><small>output (blank = auto)</small><input name="out" placeholder="file.iso"></label>
     <label><small>connections (1-32)</small><input name="conns" type="number" value="8" min="1" max="32"></label>
   </div>
   <label><small>checksum (optional) — 'sha256:hex', 'md5:hex', or bare hex</small><input name="checksum" placeholder="sha256:..."></label>
   <div class="row">
     <label style="flex-direction:row;align-items:center;gap:8px"><input type="checkbox" name="grab" value="1" style="width:auto"> <span>Video / playlist — grab via yt-dlp (YouTube, Bilibili, Niconico, Naver, …)</span></label>
     <label><small>quality</small><select name="quality"><option value="">best</option><option>1080p</option><option>720p</option><option>480p</option><option>360p</option><option value="audio">audio (mp3)</option></select></label>
   </div>
   <button>Add download</button>
 </form>
 <table id="t"><thead><tr><th>file</th><th>status</th><th>progress</th><th>size</th><th>speed</th><th>conns</th><th>verify</th></tr></thead><tbody></tbody></table>
</main>
<script>
const prev={}; // out -> {downloaded, t}
function human(n){if(n<1024)return n+'B';const u=['K','M','G','T'];let i=-1,v=n;while(v>=1024&&i<3){v/=1024;i++}return v.toFixed(1)+u[i]+'iB'}
document.getElementById('f').onsubmit=async e=>{e.preventDefault();
  await fetch('/api/add',{method:'POST',body:new FormData(e.target)});e.target.querySelector('textarea').value=''};
async function tick(){
  let r; try{r=await (await fetch('/api/list')).json()}catch(e){return}
  const now=Date.now(), tb=document.querySelector('#t tbody'); tb.innerHTML='';
  for(const j of r){
    const pct=j.size>0?(j.downloaded/j.size*100):0;
    const p=prev[j.out]; let spd=0;
    if(p&&now>p.t){spd=(j.downloaded-p.d)/((now-p.t)/1000)}
    prev[j.out]={d:j.downloaded,t:now};
    const tr=document.createElement('tr');
    tr.innerHTML=
      '<td>'+(j.out||'?')+(j.mirrors>1?' <small>('+j.mirrors+' mirrors)</small>':'')+'</td>'+
      '<td class="st-'+j.status+'">'+j.status+(j.err?' <small>'+j.err+'</small>':'')+'</td>'+
      '<td><div class="bar"><i style="width:'+pct.toFixed(1)+'%"></i></div><small>'+pct.toFixed(1)+'%</small></td>'+
      '<td>'+human(j.downloaded)+' / '+(j.size>0?human(j.size):'?')+'</td>'+
      '<td>'+(j.status==='running'?human(spd)+'/s':'-')+'</td>'+
      '<td>'+j.active+'</td>'+
      '<td>'+(j.verify?'<span class="v-'+j.verify+'">'+j.verify+'</span>':'-')+'</td>';
    tb.appendChild(tr);
  }
}
setInterval(tick,500);tick();
</script>
</body></html>`

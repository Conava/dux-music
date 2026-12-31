package saverules

import (
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/transfer"
)

// Status is what save.status reports.
type Status struct {
	Format   string    `json:"format"`
	Location Location  `json:"location"`
	Rules    []Rule    `json:"rules"`
	Running  *Progress `json:"running"`
	// Items are those being saved now.
	Items []transfer.Item `json:"items"`
}

// Progress is how far the run in progress is.
type Progress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
	// Waiting is the code of why nothing is saved right now.
	Waiting string `json:"waiting,omitempty"`
}

// Status lists the settings, the rules, the run in progress and the items being
// saved.
func (r *Runner) Status() Status {
	s := r.status()
	s.Items = []transfer.Item{}
	rows, err := r.items(r.ctx, "active")
	if err != nil {
		log.Warnf("save: %v", err)
	}
	refs := make([]transfer.Ref, len(rows))
	for i, row := range rows {
		refs[i] = row.ref
	}
	if len(refs) == 0 {
		return s
	}
	st, err := r.State(r.ctx, refs, nil, false)
	if err != nil {
		log.Warnf("save: %v", err)
	}
	s.Items = st.Items
	return s
}

func (r *Runner) status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := Status{Format: r.file.format, Location: r.file.location(), Rules: slices.Clone(r.file.rules)}
	if s.Rules == nil {
		s.Rules = []Rule{}
	}
	if r.busy {
		s.Running = &Progress{r.done, r.total, r.waiting}
	}
	return s
}

// summary is what a finished run did.
type summary struct {
	reported               bool
	saved, failed, skipped int
}

func (r *Runner) send(data map[string]any) {
	if r.cfg.Publish != nil {
		r.cfg.Publish(Topic, data)
	}
}

// progress reports how far the run is, at most once per every.
func (r *Runner) progress() {
	r.mu.Lock()
	if !r.busy {
		r.mu.Unlock()
		return // the run ended on the way here, its done event stands
	}
	r.reported = true
	wait := time.Until(r.told.Add(r.every))
	if r.tell != nil || wait > 0 {
		if r.tell == nil {
			r.tell = time.AfterFunc(wait, r.sendProgress)
		}
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	r.sendProgress()
}

func (r *Runner) sendProgress() {
	r.sendMu.Lock()
	defer r.sendMu.Unlock()
	r.mu.Lock()
	r.tell = nil
	if !r.reported || r.ctx.Err() != nil {
		r.mu.Unlock()
		return // the run is over
	}
	r.told = time.Now()
	ev := map[string]any{"type": "progress", "done": r.done, "total": r.total}
	if r.waiting != "" {
		ev["waiting"] = r.waiting
	}
	r.mu.Unlock()
	r.send(ev)
}

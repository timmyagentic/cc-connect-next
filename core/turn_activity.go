package core

import (
	"slices"
	"sync"
	"time"
)

const recentActivityLimit = 20

type activityRoute struct {
	Platform           string `json:"platform"`
	BindingFingerprint string `json:"binding_fingerprint,omitempty"`
}

func activityRouteFor(p Platform) activityRoute {
	if p == nil {
		return activityRoute{}
	}
	route := activityRoute{Platform: p.Name()}
	if binding, ok := p.(PlatformBinding); ok {
		route.BindingFingerprint = BindingFingerprint(binding.RuntimeBindingID())
	}
	return route
}

func (route activityRoute) trigger(messageID string) string {
	if messageID == "" {
		return ""
	}
	return BindingFingerprint(route.Platform + "\x00" + route.BindingFingerprint + "\x00" + messageID)
}

// Keep only opaque recall keys; no message bodies, agent data, workspace paths
// or platform objects survive the turn. A single mutex protects the tracker and
// its handles. Never take an engine/state lock or do I/O under this mutex.
type turnActivityTracker struct {
	mu          sync.Mutex
	active      map[*turnActivity]struct{}
	recent      []activityRecord
	bots        map[activityRoute]*botActivity
	recalled    []string // a recall can beat the dispatched worker or a steer acknowledgement
	closed      bool
	watchers    map[chan<- struct{}]struct{}
	queuedTotal int
}

// A FIFO can outlive an individual turn or be waiting behind a synthetic
// heartbeat or scheduled job. Its depth belongs to the queue, not a task.
type activityQueue struct {
	tracker *turnActivityTracker
	depth   int
}

// Caller holds state.mu. Apply the change once, including when a stopped
// queue is subsequently cleared by the drain loop.
func (state *interactiveState) syncQueueActivityLocked() {
	q := &state.activityQueue
	if q.tracker == nil {
		return
	}
	n := len(state.pendingMessages)
	if state.stopped {
		n = 0
	}
	if n == q.depth {
		return
	}
	tr := q.tracker
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.closed {
		return
	}
	tr.queuedTotal += n - q.depth
	q.depth = n
	if a := state.activity; a != nil {
		if _, live := tr.active[a]; live {
			a.Queued, a.UpdatedAt = n, time.Now().UTC()
		}
	}
	tr.notifyLocked()
}

type activityRecord struct {
	activityTask
	trigger string
}

type botActivity struct {
	activityBot
	received, submitted, replied, failed string
}

// Send can finish after the terminal event. Both callbacks must refer to the
// same turn, even if a queued successor now owns the same interactiveState.
type turnActivity struct {
	tracker *turnActivityTracker
	activityRecord
	resuming, submitted, completed, replied bool
}

// Shutdown has a bounded wait. A stuck writer must not resurrect a task after
// the engine has stopped or advertise an unconfirmed outcome as a success.
func (tr *turnActivityTracker) close() {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.closed = true
	tr.active = nil
	tr.queuedTotal = 0
	tr.notifyLocked()
	tr.watchers = nil
}

// Each event stream owns one buffered signal across all projects. No sender
// closes it: disconnecting removes the subscription, even during shutdown.
func (tr *turnActivityTracker) subscribe(ch chan<- struct{}) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.closed {
		return
	}
	if tr.watchers == nil {
		tr.watchers = make(map[chan<- struct{}]struct{})
	}
	tr.watchers[ch] = struct{}{}
}

func (tr *turnActivityTracker) unsubscribe(ch chan<- struct{}) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	delete(tr.watchers, ch)
}

func (tr *turnActivityTracker) notify() {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.notifyLocked()
}

func (tr *turnActivityTracker) notifyLocked() {
	for ch := range tr.watchers {
		select {
		case ch <- struct{}{}:
		default: // this client already has an unread invalidation
		}
	}
}

func (tr *turnActivityTracker) snapshot(project string, out *activityOverview) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	out.QueuedTotal += tr.queuedTotal
	for turn := range tr.active {
		task := turn.activityTask
		task.Project = project
		out.Tasks = append(out.Tasks, task)
	}
	for _, record := range tr.recent {
		task := record.activityTask
		task.Project = project
		out.Recent = append(out.Recent, task)
	}
	for _, bot := range tr.bots {
		item := bot.activityBot
		item.Project = project
		out.Bots = append(out.Bots, item)
	}
}

// A platform name alone cannot identify one of several bots in a project.
func (tr *turnActivityTracker) botLocked(route activityRoute) *botActivity {
	if route.BindingFingerprint == "" {
		return nil
	}
	if tr.bots == nil {
		tr.bots = make(map[activityRoute]*botActivity)
	}
	if tr.bots[route] == nil {
		tr.bots[route] = &botActivity{activityBot: activityBot{activityRoute: route}}
	}
	return tr.bots[route]
}

func (tr *turnActivityTracker) received(p Platform, messageID string) {
	route := activityRouteFor(p)
	tr.mu.Lock()
	defer tr.mu.Unlock()
	trigger := route.trigger(messageID)
	if tr.closed || slices.Contains(tr.recalled, trigger) {
		return
	}
	if bot := tr.botLocked(route); bot != nil {
		bot.received, bot.ReceivedAt = trigger, time.Now().UTC()
		tr.notifyLocked()
	}
}

func (tr *turnActivityTracker) recall(p Platform, messageID string) {
	if messageID == "" {
		return
	}
	route := activityRouteFor(p)
	trigger := route.trigger(messageID)
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if len(tr.recalled) == recentActivityLimit {
		tr.recalled = slices.Delete(tr.recalled, 0, 1)
	}
	tr.recalled = append(tr.recalled, trigger)
	defer tr.notifyLocked()
	for turn := range tr.active {
		if turn.trigger == trigger {
			delete(tr.active, turn)
		}
	}
	tr.recent = slices.DeleteFunc(tr.recent, func(record activityRecord) bool {
		return record.trigger == trigger
	})
	if bot := tr.bots[route]; bot != nil {
		if bot.received == trigger {
			bot.ReceivedAt = time.Time{}
		}
		if bot.submitted == trigger {
			bot.SubmittedAt = time.Time{}
		}
		if bot.replied == trigger {
			bot.RepliedAt = time.Time{}
		}
		if bot.failed == trigger {
			bot.FailedAt, bot.FailureStage = time.Time{}, ""
		}
		if bot.ReceivedAt.IsZero() && bot.SubmittedAt.IsZero() && bot.RepliedAt.IsZero() && bot.FailedAt.IsZero() {
			delete(tr.bots, route)
		}
	}
}

func (e *Engine) startActivity(p Platform, messageID string, session *Session, sessions *SessionManager, workspace string, recovery *chatRecovery, started time.Time) *turnActivity {
	tr := &e.activity
	task := activityTask{
		activityRoute: activityRouteFor(p), SessionID: session.ID,
		Scoped: workspace != "" || sessions == nil || sessions != e.sessions || session.ID == "" || sessions.FindByID(session.ID) != session,
		State:  "starting", StartedAt: started.UTC(), UpdatedAt: started.UTC(),
	}
	if workspace != "" {
		// Each workspace has its own s1, s2, ... namespace.
		task.Label = session.ID + " · " + BindingFingerprint(workspace)[:8]
	}
	if recovery != nil && recovery.resuming {
		task.State = "recovering"
	}
	turn := &turnActivity{
		tracker:        tr,
		activityRecord: activityRecord{activityTask: task, trigger: task.trigger(messageID)},
		resuming:       recovery.resumesNativeTurn(),
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.closed || slices.Contains(tr.recalled, turn.trigger) {
		return nil
	}
	if tr.active == nil {
		tr.active = make(map[*turnActivity]struct{})
	}
	tr.active[turn] = struct{}{}
	tr.notifyLocked()
	return turn
}

// Caller holds state.mu after removing the head of the FIFO.
func (e *Engine) startQueuedActivityLocked(state *interactiveState, q queuedMessage, session *Session, sessions *SessionManager, started time.Time) *turnActivity {
	state.syncQueueActivityLocked()
	a := e.startActivity(q.platform, q.messageID, session, sessions, state.workspaceDir, q.chatRecovery, started)
	a.queued(len(state.pendingMessages))
	state.activity = a
	return a
}

// Nil handles are scheduled or background work. Finished and recalled handles
// are inert, including when an old writer unblocks after cancellation.
func (a *turnActivity) update(fn func()) {
	if a == nil {
		return
	}
	a.tracker.mu.Lock()
	defer a.tracker.mu.Unlock()
	if _, live := a.tracker.active[a]; live {
		a.UpdatedAt = time.Now().UTC()
		fn()
		a.tracker.notifyLocked()
	}
}

func (a *turnActivity) discard() {
	a.update(func() { delete(a.tracker.active, a) })
}

func (a *turnActivity) phase(phase string) {
	a.update(func() {
		if a.State != "stopping" {
			a.State = phase
		}
	})
}

func (a *turnActivity) queued(n int) {
	a.update(func() { a.Queued = n })
}

func (a *turnActivity) steer(p Platform, messageID string) {
	route := activityRouteFor(p)
	a.update(func() {
		a.activityRoute, a.trigger = route, route.trigger(messageID)
		if slices.Contains(a.tracker.recalled, a.trigger) {
			delete(a.tracker.active, a)
			return
		}
		if bot := a.tracker.botLocked(route); bot != nil {
			bot.submitted, bot.SubmittedAt = a.trigger, a.UpdatedAt
		}
	})
}

func (a *turnActivity) sent(err error) {
	a.update(func() {
		if err != nil {
			a.finishLocked("prompt_send")
			return
		}
		a.submitted = true
		if a.State == "starting" || (a.State == "recovering" && a.resuming) {
			a.State = "running"
		}
		// Resuming an existing native turn does not prove a new submission.
		if !a.resuming {
			if bot := a.tracker.botLocked(a.activityRoute); bot != nil {
				bot.submitted, bot.SubmittedAt = a.trigger, a.UpdatedAt
			}
		}
		if a.completed {
			a.finishLocked("")
		}
	})
}

func (a *turnActivity) complete(replied bool) {
	a.update(func() {
		a.completed, a.replied = true, replied
		if a.submitted {
			a.finishLocked("")
		}
	})
}

func (a *turnActivity) interrupt() {
	a.update(func() {
		a.State = "stopping"
		a.finishLocked("")
	})
}

func (a *turnActivity) fail(stage string) {
	a.update(func() { a.finishLocked(stage) })
}

func (a *turnActivity) finishLocked(stage string) {
	tr := a.tracker
	delete(tr.active, a)
	a.FinishedAt, a.Queued = a.UpdatedAt, 0
	switch {
	case a.State == "stopping":
		a.State = "stopped"
	case stage != "":
		a.State = "failed"
		if bot := tr.botLocked(a.activityRoute); bot != nil {
			bot.failed, bot.FailedAt, bot.FailureStage = a.trigger, a.FinishedAt, stage
		}
	default:
		a.State = "completed"
		if a.replied {
			if bot := tr.botLocked(a.activityRoute); bot != nil {
				bot.replied, bot.RepliedAt = a.trigger, a.FinishedAt
			}
		}
	}
	if len(tr.recent) == recentActivityLimit {
		tr.recent = slices.Delete(tr.recent, 0, 1)
	}
	tr.recent = append(tr.recent, a.activityRecord)
}

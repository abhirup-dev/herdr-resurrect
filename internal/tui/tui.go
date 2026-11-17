// Package tui is the browse picker: sessions -> snapshots -> plan with
// per-agent restore selection and a layout preview. Built on bubbles
// list and spinner primitives.
package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/abhirup-dev/herdr-resurrect/internal/activity"
	archiveop "github.com/abhirup-dev/herdr-resurrect/internal/archive"
	"github.com/abhirup-dev/herdr-resurrect/internal/brands"
	"github.com/abhirup-dev/herdr-resurrect/internal/capture"
	"github.com/abhirup-dev/herdr-resurrect/internal/kitty"
	"github.com/abhirup-dev/herdr-resurrect/internal/manifest"
	"github.com/abhirup-dev/herdr-resurrect/internal/planner"
	"github.com/abhirup-dev/herdr-resurrect/internal/resume"
	"github.com/abhirup-dev/herdr-resurrect/internal/strategy"
)

type mode int

const (
	viewSessions mode = iota
	viewSnapshots
	viewInspect
	viewCapture
	// viewPlan is the unreachable legacy single-snapshot diff UI, retained
	// temporarily as a reference while the additive planner settles.
	viewPlan
)

type sessionRow struct {
	name     string
	running  bool
	snaps    []string
	last     string
	latest   *manifest.Snapshot
	agents   int
	activity activity.Summary

	// Current live activity. liveAgents == -1 means the agent query failed;
	// staleness compares this count with the latest full snapshot.
	liveAgents     int
	liveWorkspaces int
}

type snapshotRow struct {
	path string
	snap *manifest.Snapshot
	err  error
}

type workspaceTarget struct {
	key       string
	workspace manifest.Workspace
	snapshot  *manifest.Snapshot
	path      string
	isLast    bool
}

type workspaceSelection struct {
	target   workspaceTarget
	selected planner.Selection
}

type inspectNode struct {
	kind      nodeKind
	tabIndex  int
	paneIndex int
	focusable bool
}

type planData struct {
	snap    *manifest.Snapshot
	path    string
	plan    *resume.Plan
	planErr string
	running bool
	sel     []bool // per plan.Panes index
}

type model struct {
	mode                         mode
	width                        int
	height                       int
	sessions                     []sessionRow
	archivedStateSummaryStrategy activity.ArchivedStateSummaryStrategy
	snaps                        []snapshotRow
	targets                      []workspaceTarget
	workspacePlan                map[string]workspaceSelection
	live                         *manifest.Snapshot
	compiled                     *planner.Plan
	plannerCursor                int
	plannerScroll                int
	plannerTreeScroll            int
	inspectTarget                workspaceTarget
	inspectCursor                int
	inspectScroll                int
	inspectPreview               bool
	sessList                     list.Model
	snapList                     list.Model
	planList                     list.Model
	captureInput                 textinput.Model
	captureSession               string
	captureSessions              []string
	captureLive                  *manifest.Snapshot
	captureSelection             planner.Selection
	captureCursor                int
	captureScroll                int
	captureReturnMode            mode
	namingCapture                bool
	archiveLive                  *manifest.Snapshot
	archiveName                  string
	archivePath                  string
	archivePreSaved              bool
	archiveReused                bool
	archivePreview               bool
	archiveScroll                int
	startupCmd                   tea.Cmd
	stopCurrentMode              bool
	spin                         spinner.Model
	spinning                     bool
	preview                      bool
	previewCursor                int
	previewScroll                int
	confirm                      string
	confirmScroll                int
	currentRelaunch              *manifest.Pane
	cur                          *sessionRow
	curSnap                      string
	plan                         *planData
	note                         string
	err                          error
}

type planMsg struct {
	pd  *planData
	err error
}
type refreshedMsg struct {
	err  error
	note string
}

type plannerLiveMsg struct {
	live *manifest.Snapshot
	err  error
}

type currentRelaunchMsg struct {
	pane manifest.Pane
	err  error
}

// icons is the per-kind kitty image id registry, assigned once in Run before
// the program starts. Zero value (no kitty protocol) makes icon() fall back
// to the colored glyph.
var icons kitty.Icons

type Options struct {
	StopCurrent bool
}

func forceImages() bool {
	if value, set := os.LookupEnv("HERDR_RESURRECT_FORCE_IMAGES"); set {
		return value == "1"
	}
	return os.Getenv("HERDR_ARCHIVE_FORCE_IMAGES") == "1"
}

func Run(options Options) error {
	captureInput := textinput.New()
	captureInput.Placeholder = "optional — defaults to date and time"
	captureInput.Prompt = ""
	captureInput.CharLimit = 72
	captureInput.SetWidth(48)
	spin := spinner.New(spinner.WithSpinner(spinner.Dot))
	spin.Style = styTitle
	m := &model{
		width:                        96,
		height:                       24,
		spin:                         spin,
		captureInput:                 captureInput,
		archivedStateSummaryStrategy: &activity.RecentPeak{Window: 7 * 24 * time.Hour},
		workspacePlan:                map[string]workspaceSelection{},
	}
	if err := m.loadSessions(); err != nil {
		return err
	}
	if len(m.sessions) == 0 {
		return fmt.Errorf("no herdr sessions found")
	}
	m.sessList = newSessionList()
	m.snapList = newSnapshotList()
	m.planList = newList()
	m.planList.SetFilteringEnabled(false)
	m.syncSessionList()
	m.selectInvokingSession()
	if options.StopCurrent {
		m.stopCurrentMode = true
		item, ok := m.sessList.SelectedItem().(sessionItem)
		if !ok || invokingSessionName() == "" {
			return fmt.Errorf("stop-current must run inside a Herdr session")
		}
		for i := range m.sessions {
			if m.sessions[i].name == item.row.name {
				m.cur = &m.sessions[i]
				break
			}
		}
		if m.cur == nil || !m.cur.running {
			return fmt.Errorf("invoking Herdr session is not running")
		}
		m.spinning = true
		m.note = "capturing current session…"
		m.startupCmd = tea.Batch(loadSavedStopPlanCmd(m.cur.name), m.spin.Tick)
	}
	// brand images: transmit the embedded logos quietly and create virtual
	// placements; rows then reference them via unicode-placeholder cells,
	// which travel through bubbletea frames as ordinary styled text.
	// Inside a herdr pane the multiplexer eats the graphics protocol (its
	// experimental kitty_graphics flag does not forward pane graphics in
	// 0.8.x), so placeholders would render as blank cells — glyphs there.
	// HERDR_RESURRECT_FORCE_IMAGES=1 overrides for testing a future herdr.
	// HERDR_ARCHIVE_FORCE_IMAGES remains a deprecated compatibility alias.
	if kitty.Capable() && (os.Getenv("HERDR_ENV") != "1" || forceImages()) {
		icons = kitty.Setup(os.Stdout, brands.Logo, brands.Kinds)
		defer fmt.Fprint(os.Stdout, kitty.DeleteAll())
	}
	_, err := tea.NewProgram(m).Run()
	return err
}

// icon renders the kind's mark: the real brand image as two placeholder
// cells on kitty-graphics terminals, the colored glyph inside herdr panes
// (herdr eats the graphics protocol) and on terminals with no image
// protocol at all.
func icon(kind, title string) string {
	if id, ok := icons.Icon(kind, 1); ok {
		return kitty.Placeholder(id, 2, 1)[0]
	}
	return strategy.GlyphStyled(kind, title)
}

func newList() list.Model {
	delegate := list.NewDefaultDelegate()
	delegate.Styles = archiveItemStyles()
	l := list.New([]list.Item{}, delegate, 88, 10)
	l.SetShowTitle(false)
	l.SetShowStatusBar(false)
	l.SetShowHelp(false)
	l.SetFilteringEnabled(true)
	return l
}

func newSessionList() list.Model {
	l := list.New([]list.Item{}, newSessionDelegate(false), 88, 10)
	l.SetShowTitle(false)
	l.SetShowStatusBar(false)
	l.SetShowHelp(false)
	l.SetFilteringEnabled(true)
	return l
}

func newSnapshotList() list.Model {
	delegate := list.NewDefaultDelegate()
	delegate.Styles = archiveItemStyles()
	delegate.SetHeight(3)
	delegate.SetSpacing(1)
	l := list.New([]list.Item{}, delegate, 88, 10)
	l.SetShowTitle(false)
	l.SetShowStatusBar(false)
	l.SetShowHelp(false)
	l.SetFilteringEnabled(true)
	return l
}

func (m *model) setListBackground(_ bool) {
	styles := archiveItemStyles()

	m.sessList.SetDelegate(newSessionDelegate(sessionRowsWrap(m.sessions, m.sessList.Width())))

	standard := list.NewDefaultDelegate()
	standard.Styles = styles
	m.planList.SetDelegate(standard)

	snapshots := list.NewDefaultDelegate()
	snapshots.Styles = styles
	snapshots.SetHeight(3)
	snapshots.SetSpacing(1)
	m.snapList.SetDelegate(snapshots)
}

// ---- data -------------------------------------------------------------

func (m *model) loadSessions() error {
	sess, err := capture.Sessions()
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, s := range sess {
		seen[s.Name] = true
	}
	entries, _ := os.ReadDir(manifest.DefaultRoot())
	for _, e := range entries {
		if !e.IsDir() || !archiveSessionName(e.Name()) || seen[e.Name()] {
			continue
		}
		sess = append(sess, capture.SessionInfo{Name: e.Name()})
	}
	m.sessions = nil
	now := time.Now()
	for i := range sess {
		row := sessionRow{name: sess[i].Name, running: sess[i].Running, liveAgents: -1}
		dir := manifest.Dir("", row.name)
		row.last, _ = filepath.EvalSymlinks(filepath.Join(dir, "last"))
		matches, _ := filepath.Glob(filepath.Join(dir, "herdr_*.json"))
		sort.Sort(sort.Reverse(sort.StringSlice(matches)))
		row.snaps = matches
		var history []*manifest.Snapshot
		for _, path := range matches {
			snapshot, err := manifest.Load(path)
			if err != nil {
				continue
			}
			history = append(history, snapshot)
			if snapshot.CaptureScope == nil && (row.latest == nil || snapshot.CreatedAt.After(row.latest.CreatedAt)) {
				row.latest = snapshot
			}
		}
		if m.archivedStateSummaryStrategy != nil {
			row.activity = m.archivedStateSummaryStrategy.Summarize(history, now)
		}
		row.agents = row.activity.LiveAgents
		if row.running {
			if agents, workspaces, err := capture.LiveActivity(row.name); err == nil {
				row.liveAgents = agents
				row.liveWorkspaces = workspaces
			}
		}
		m.sessions = append(m.sessions, row)
	}
	return nil
}

func archiveSessionName(name string) bool {
	return name != "" && !strings.HasPrefix(name, ".")
}

func (m *model) refreshSessions() {
	name := ""
	if m.mode == viewSessions {
		if i, ok := m.sessList.SelectedItem().(sessionItem); ok {
			name = i.row.name
		}
	}
	if m.cur != nil {
		name = m.cur.name
	}
	_ = m.loadSessions()
	m.syncSessionList()
	if name != "" {
		for i, item := range m.sessList.Items() {
			if s, ok := item.(sessionItem); ok && s.row.name == name {
				m.sessList.Select(i)
				if m.cur != nil {
					m.cur = &m.sessions[i]
					m.loadSnaps()
				}
				break
			}
		}
	}
}

func (m *model) loadSnaps() {
	m.snaps = nil
	m.targets = nil
	m.plannerScroll = 0
	m.plannerTreeScroll = 0
	if m.cur == nil {
		return
	}
	paths := append([]string(nil), m.cur.snaps[:min(3, len(m.cur.snaps))]...)
	if m.cur.last != "" && !slices.Contains(paths, m.cur.last) {
		paths = append(paths, m.cur.last)
	}
	var workspaceOrder []string
	grouped := map[string][]workspaceTarget{}
	for _, path := range paths {
		row := snapshotRow{path: path}
		row.snap, row.err = manifest.Load(path)
		m.snaps = append(m.snaps, row)
		if row.err != nil || row.snap == nil {
			continue
		}
		for _, workspace := range row.snap.Workspaces {
			key := workspaceKey(workspace)
			if _, ok := grouped[key]; !ok {
				workspaceOrder = append(workspaceOrder, key)
			}
			grouped[key] = append(grouped[key], workspaceTarget{
				key:       key,
				workspace: workspace,
				snapshot:  row.snap,
				path:      path,
				isLast:    path == m.cur.last,
			})
		}
	}
	hasCurrent := func(targets []workspaceTarget) bool {
		for _, target := range targets {
			if target.isLast {
				return true
			}
		}
		return false
	}
	sort.SliceStable(workspaceOrder, func(i, j int) bool {
		leftCurrent, rightCurrent := hasCurrent(grouped[workspaceOrder[i]]), hasCurrent(grouped[workspaceOrder[j]])
		if leftCurrent != rightCurrent {
			return leftCurrent
		}
		leftTime := grouped[workspaceOrder[i]][0].snapshot.CreatedAt
		rightTime := grouped[workspaceOrder[j]][0].snapshot.CreatedAt
		if !leftTime.Equal(rightTime) {
			return leftTime.After(rightTime)
		}
		return workspaceOrder[i] < workspaceOrder[j]
	})
	for _, key := range workspaceOrder {
		targets := grouped[key]
		sort.SliceStable(targets, func(i, j int) bool {
			if targets[i].isLast != targets[j].isLast {
				return targets[i].isLast
			}
			return targets[i].snapshot.CreatedAt.After(targets[j].snapshot.CreatedAt)
		})
		m.targets = append(m.targets, targets...)
	}
	if m.plannerCursor >= len(m.targets) {
		m.plannerCursor = max(0, len(m.targets)-1)
	}
	m.syncSnapList()
}

func loadPlanCmd(session, snapPath string) tea.Cmd {
	return func() tea.Msg {
		pd := &planData{path: snapPath}
		snap, err := manifest.Load(snapPath)
		if err != nil {
			return planMsg{err: err}
		}
		pd.snap = snap
		// Native agent restoration is asynchronous. Wait for the session to
		// settle before taking the live capture used by the restoration plan.
		resume.Settle(session, 6*time.Second)
		live, err := capture.Session(capture.Options{Session: session})
		pd.running = err == nil
		if err != nil {
			pd.planErr = fmt.Sprintf("%v", err)
			return planMsg{pd: pd}
		}
		pd.plan = resume.Diff(snap, live)
		pd.sel = make([]bool, len(pd.plan.Panes))
		for i, pp := range pd.plan.Panes {
			switch pp.Action {
			case resume.Replace, resume.Relaunch, resume.Resurrect:
				pd.sel[i] = true
			}
		}
		return planMsg{pd: pd}
	}
}

func loadCurrentRelaunchCmd(session, paneID string) tea.Cmd {
	return func() tea.Msg {
		pane, err := resume.CurrentPane(session, paneID)
		return currentRelaunchMsg{pane: pane, err: err}
	}
}

func captureSessionsCmd(sessions []string, name string, paneIDs []string) tea.Cmd {
	targets := append([]string(nil), sessions...)
	selectedPanes := append([]string(nil), paneIDs...)
	return func() tea.Msg {
		if len(targets) == 0 {
			return refreshedMsg{err: fmt.Errorf("no running sessions to capture")}
		}
		self, err := os.Executable()
		if err != nil {
			return refreshedMsg{err: err}
		}
		var failures []string
		captured := 0
		for _, session := range targets {
			args := []string{"capture", "--session", session, "--name", name}
			for _, paneID := range selectedPanes {
				args = append(args, "--pane", paneID)
			}
			cmd := exec.Command(self, args...)
			if err := cmd.Run(); err != nil {
				failures = append(failures, session)
				continue
			}
			captured++
		}
		if len(failures) > 0 {
			return refreshedMsg{err: fmt.Errorf("captured %d/%d sessions; failed: %s",
				captured, len(targets), strings.Join(failures, ", "))}
		}
		note := "captured “" + name + "”"
		if len(targets) > 1 {
			note = fmt.Sprintf("captured “%s” across %d sessions", name, len(targets))
		}
		return refreshedMsg{note: note}
	}
}

// ---- list sync ---------------------------------------------------------

type sessionItem struct {
	row   sessionRow
	width int
}

func (i sessionItem) Title() string {
	badge := styBad.Render("stopped")
	switch {
	case i.row.stale():
		badge = styOK.Render("running") + styWarn.Render("/stale")
	case i.row.running:
		badge = styOK.Render("running")
	}
	return fmt.Sprintf("%s  %s", i.row.name, badge)
}
func (i sessionItem) Description() string {
	return sessionActivityDescription(i.row, i.width)
}

// stale: the server is up but captured agents have been closed.
func (r *sessionRow) stale() bool {
	return r.running && r.liveAgents >= 0 && r.liveAgents < r.agents
}
func (i sessionItem) FilterValue() string { return i.row.name }

type snapshotItem struct {
	row    snapshotRow
	isLast bool
}

func (i snapshotItem) Title() string {
	badge := styDim.Render("○")
	if i.isLast {
		badge = styOK.Render("● CURRENT")
	}
	if i.row.err != nil || i.row.snap == nil {
		return badge + "  unreadable snapshot"
	}
	created := i.row.snap.CreatedAt.Local()
	return fmt.Sprintf("%s  %s %s", badge, snapshotWhen(created), styDim.Render("· "+relTime(created)))
}
func (i snapshotItem) Description() string {
	if i.row.err != nil {
		return styBad.Render(i.row.err.Error())
	}
	if i.row.snap == nil {
		return ""
	}
	_, size, agents := snapshotStats(i.row.snap)
	tabs := 0
	for _, workspace := range i.row.snap.Workspaces {
		tabs += len(workspace.Tabs)
	}
	transcripts := humanBytes(size) + " transcripts"
	if size == 0 {
		transcripts = "transcripts unavailable"
	}
	metrics := fmt.Sprintf("%d %s · %d %s · %d %s · %s", agents, plural(agents, "agent"),
		len(i.row.snap.Workspaces), plural(len(i.row.snap.Workspaces), "workspace"),
		tabs, plural(tabs, "tab"), transcripts)
	if captured, total := i.row.snap.CapturedPaneCount(); i.row.snap.CaptureScope != nil {
		metrics = fmt.Sprintf("curated %d/%d panes · %s", captured, total, metrics)
	}
	return metrics + "\n" + agentRoster(i.row.snap)
}
func (i snapshotItem) FilterValue() string {
	return filepath.Base(i.row.path)
}

func (m *model) syncSessionList() {
	width := m.sessList.Width()
	m.sessList.SetDelegate(newSessionDelegate(sessionRowsWrap(m.sessions, width)))
	items := make([]list.Item, 0, len(m.sessions))
	for _, s := range m.sessions {
		items = append(items, sessionItem{row: s, width: width})
	}
	m.sessList.SetItems(items)
}

func invokingSessionName() string {
	socket := filepath.Clean(os.Getenv("HERDR_SOCKET_PATH"))
	if socket == "." || socket == "" {
		return ""
	}
	dir := filepath.Dir(socket)
	if filepath.Base(filepath.Dir(dir)) == "sessions" {
		return filepath.Base(dir)
	}
	if filepath.Base(socket) == "herdr.sock" {
		return "default"
	}
	return ""
}

// pluginContext is the invocation context herdr injects into a plugin pane as
// HERDR_PLUGIN_CONTEXT_JSON. Only the fields this browser needs are declared.
type pluginContext struct {
	WorkspaceID   string `json:"workspace_id"`
	TabID         string `json:"tab_id"`
	FocusedPaneID string `json:"focused_pane_id"`
}

func invokingContext() pluginContext {
	var context pluginContext
	raw := strings.TrimSpace(os.Getenv("HERDR_PLUGIN_CONTEXT_JSON"))
	if raw == "" {
		return context
	}
	_ = json.Unmarshal([]byte(raw), &context)
	return context
}

// invokingPaneID resolves the pane the user was looking at when the browser
// opened.
//
// Herdr does not give a plugin pane the HERDR_PANE_ID of the pane that invoked
// it. A process running directly in a pane gets HERDR_PANE_ID; a plugin pane
// instead gets HERDR_PLUGIN_CONTEXT_JSON, whose focused_pane_id names the pane
// that was focused when it opened. The browser is declared with popup
// placement, so that field is the one carrying the user's intent. Reading only
// HERDR_PANE_ID made every restart from the keybinding fail with "requires an
// invoking Herdr pane".
//
// HERDR_ACTIVE_PANE_ID is checked next because herdr uses that spelling for
// some placements, and plain HERDR_PANE_ID last, for `herdr-resurrect browse`
// run directly in a pane. In that final case it names the browser's own pane;
// restarting it is refused separately by the self-restart guard in resume.
func invokingPaneID() string {
	if focused := strings.TrimSpace(invokingContext().FocusedPaneID); focused != "" {
		return focused
	}
	if active := strings.TrimSpace(os.Getenv("HERDR_ACTIVE_PANE_ID")); active != "" {
		return active
	}
	return strings.TrimSpace(os.Getenv("HERDR_PANE_ID"))
}

// invokingWorkspaceID resolves the workspace by the same precedence.
func invokingWorkspaceID() string {
	if workspace := strings.TrimSpace(invokingContext().WorkspaceID); workspace != "" {
		return workspace
	}
	if active := strings.TrimSpace(os.Getenv("HERDR_ACTIVE_WORKSPACE_ID")); active != "" {
		return active
	}
	return strings.TrimSpace(os.Getenv("HERDR_WORKSPACE_ID"))
}

func (m *model) selectInvokingSession() {
	name := invokingSessionName()
	if name == "" {
		return
	}
	for index, session := range m.sessions {
		if session.name == name {
			m.sessList.Select(index)
			return
		}
	}
}

func (m *model) syncSnapList() {
	items := make([]list.Item, 0, len(m.snaps))
	for _, r := range m.snaps {
		items = append(items, snapshotItem{row: r, isLast: m.cur != nil && r.path == m.cur.last})
	}
	m.snapList.SetItems(items)
}

type planItem struct {
	index    int
	pane     resume.PanePlan
	selected bool
}

func (i planItem) Title() string {
	box := "[ ]"
	if i.selected {
		box = "[x]"
	}
	if i.pane.Manifest.Agent == "" {
		box = " · "
	}
	kind := i.pane.Manifest.Agent
	if kind == "" {
		kind = "shell"
	}
	provider := strategy.ProviderLabel(i.pane.Manifest.Agent, i.pane.Manifest.Env)
	context := ""
	if provider != "" && provider != kind {
		context = styDim.Render(" · " + provider)
	}
	action := string(i.pane.Action)
	label := actionLabel(i.pane.Action)
	style, ok := styVerdict[action]
	if !ok {
		style = styDim
	}
	return fmt.Sprintf("%s %s %s%s  %s", box, icon(kind, i.pane.Manifest.Title),
		i.pane.Manifest.Key, context, style.Render(label))
}

func (i planItem) Description() string {
	reason := i.pane.Reason
	switch i.pane.Action {
	case resume.ShellKeep:
		reason = "shell preserved at captured cwd"
	case resume.KeepNative:
		if reason == "" {
			reason = "live environment matches snapshot"
		}
	}
	if size := strategy.TranscriptSize(i.pane.Manifest.Agent, i.pane.Manifest.SID, i.pane.Manifest.Env); size > 0 {
		reason += " · " + humanBytes(size) + " transcript"
	}
	return reason
}

func (i planItem) FilterValue() string {
	return i.pane.Manifest.Key + " " + i.pane.Manifest.Agent + " " +
		strategy.ProviderLabel(i.pane.Manifest.Agent, i.pane.Manifest.Env) + " " +
		string(i.pane.Action) + " " + i.pane.Reason
}

func (m *model) syncPlanList() {
	if m.plan == nil || m.plan.plan == nil {
		m.planList.SetItems(nil)
		return
	}
	cursor := m.planList.Index()
	items := make([]list.Item, 0, len(m.plan.plan.Panes))
	// Put decisions first, healthy panes second, and keep shell-only details in
	// the summary/preview where they are useful without cluttering restoration.
	for _, actionable := range []bool{true, false} {
		for i, pane := range m.plan.plan.Panes {
			isActionable := pane.Action == resume.Replace || pane.Action == resume.Relaunch || pane.Action == resume.Resurrect
			if pane.Action == resume.ShellKeep || isActionable != actionable {
				continue
			}
			items = append(items, planItem{index: i, pane: pane, selected: m.plan.sel[i]})
		}
	}
	m.planList.SetItems(items)
	if cursor >= 0 && cursor < len(items) {
		m.planList.Select(cursor)
	}
}

func targetAllowed(target workspaceTarget) planner.Selection {
	keys := target.snapshot.CapturedPaneKeys(target.workspace.ID)
	if keys == nil {
		return nil
	}
	return planner.Selection(keys)
}

func selectedPaneCount(selection workspaceSelection, live *manifest.Snapshot) (selected, total, liveCount int) {
	return planner.RestorableCountWithin(selection.target.workspace, selection.selected,
		planner.Analyze(selection.target.workspace, live), targetAllowed(selection.target))
}

const nothingToResurrectNote = "Nothing to resurrect — all captured panes are already live."

func (m *model) explainAllCapturedPanesLive() bool {
	selection, ok := m.workspacePlan[m.inspectTarget.key]
	if !ok {
		selection = workspaceSelection{target: m.inspectTarget, selected: planner.Selection{}}
	}
	_, total, liveCount := selectedPaneCount(selection, m.live)
	if total != 0 || liveCount == 0 {
		return false
	}
	m.note = nothingToResurrectNote
	return true
}

func selectWholeTarget(target workspaceTarget, live *manifest.Snapshot) workspaceSelection {
	states := planner.Analyze(target.workspace, live)
	return workspaceSelection{target: target, selected: planner.SelectRestorableWithin(target.workspace, states, targetAllowed(target))}
}

func mapTargetSelection(previous workspaceSelection, target workspaceTarget, live *manifest.Snapshot) workspaceSelection {
	states := planner.Analyze(target.workspace, live)
	return workspaceSelection{target: target, selected: planner.MapRestorableWithin(previous.selected, target.workspace, states, targetAllowed(target))}
}

func selectionMarker(selection workspaceSelection, live *manifest.Snapshot) string {
	selected, total, _ := selectedPaneCount(selection, live)
	return triStateMarker(selected, total)
}

func (m *model) selectedWorkspaceTargets() []workspaceSelection {
	seen := map[string]bool{}
	var selected []workspaceSelection
	for _, target := range m.targets {
		if seen[target.key] {
			continue
		}
		planned, ok := m.workspacePlan[target.key]
		if !ok {
			continue
		}
		count, _, _ := selectedPaneCount(planned, m.live)
		if count == 0 {
			continue
		}
		selected = append(selected, planned)
		seen[target.key] = true
	}
	return selected
}

func loadPlannerLiveCmd(session string) tea.Cmd {
	return func() tea.Msg {
		resume.Settle(session, 2*time.Second)
		live, err := capture.Session(capture.Options{Session: session})
		return plannerLiveMsg{live: live, err: err}
	}
}

func (m *model) targetStates(target workspaceTarget) map[string]planner.PaneState {
	return planner.Analyze(target.workspace, m.live)
}

func (m *model) compileRestorationPlan() {
	if m.live == nil {
		m.compiled = nil
		return
	}
	var targets []planner.Target
	for _, selection := range m.selectedWorkspaceTargets() {
		targets = append(targets, planner.Target{
			WorkspaceKey: selection.target.key,
			SnapshotName: snapshotName(selection.target.snapshot),
			SnapshotPath: selection.target.path,
			Workspace:    selection.target.workspace,
			Selected:     selection.selected,
		})
	}
	session := ""
	if m.cur != nil {
		session = m.cur.name
	}
	m.compiled = planner.Compile(session, targets, m.live)
}

func firstFocusableNode(nodes []inspectNode) int {
	for index, node := range nodes {
		if node.focusable {
			return index
		}
	}
	return -1
}

func moveInspectCursor(nodes []inspectNode, current, delta int) int {
	for next := current + delta; next >= 0 && next < len(nodes); next += delta {
		if nodes[next].focusable {
			return next
		}
	}
	return current
}

func inspectNodes(target workspaceTarget, live *manifest.Snapshot) []inspectNode {
	states := planner.Analyze(target.workspace, live)
	allowed := targetAllowed(target)
	var nodes []inspectNode
	for tabIndex, tab := range target.workspace.Tabs {
		tabFocusable := false
		for _, pane := range tab.Panes {
			if (allowed == nil || allowed[pane.Key]) && states[pane.Key].Availability == planner.Restorable {
				tabFocusable = true
				break
			}
		}
		nodes = append(nodes, inspectNode{kind: tabNode, tabIndex: tabIndex, focusable: tabFocusable})
		for paneIndex, pane := range tab.Panes {
			nodes = append(nodes, inspectNode{
				kind:      paneNode,
				tabIndex:  tabIndex,
				paneIndex: paneIndex,
				focusable: (allowed == nil || allowed[pane.Key]) && states[pane.Key].Availability == planner.Restorable,
			})
		}
	}
	return nodes
}

func triStateMarker(selected, total int) string {
	switch {
	case selected == 0:
		return styDim.Render("○")
	case selected == total:
		return styTitle.Render("◆")
	default:
		return styWarn.Render("◐")
	}
}

func (m *model) inspectorTreeLines(preview bool) []string {
	selection, ok := m.workspacePlan[m.inspectTarget.key]
	if !ok {
		selection = workspaceSelection{target: m.inspectTarget, selected: planner.Selection{}}
	}
	states := m.targetStates(m.inspectTarget)
	allowed := targetAllowed(m.inspectTarget)
	var nodes []treeNode
	nodeIndex := 0
	for _, tab := range m.inspectTarget.workspace.Tabs {
		tabNodeIndex := nodeIndex
		nodeIndex++
		selectedCount, restorableCount, liveCount := 0, 0, 0
		for _, pane := range tab.Panes {
			if allowed != nil && !allowed[pane.Key] {
				continue
			}
			if states[pane.Key].Availability == planner.Live {
				liveCount++
				continue
			}
			restorableCount++
			if selection.selected[pane.Key] {
				selectedCount++
			}
		}

		tabName := tab.Label
		if tabName == "" {
			tabName = tab.ID
		}
		marker := triStateMarker(selectedCount, restorableCount)
		if restorableCount == 0 {
			marker = styOK.Render("●")
		}
		layout := layoutLabel(tab)
		if preview {
			layout = filteredLayoutLabel(tab, selection.selected)
		}
		tabNode := treeNode{
			Focused: !preview && tabNodeIndex == m.inspectCursor,
			Marker:  marker,
			Label:   styTreeLabel.Render(clipLabel(tabName, 28)),
			Metadata: []string{
				treeNeutral(layout),
			},
		}
		if liveCount > 0 && !preview {
			tabNode.Metadata = append(tabNode.Metadata, treeLive(fmt.Sprintf("%d live", liveCount)))
		}

		for _, pane := range tab.Panes {
			paneNodeIndex := nodeIndex
			nodeIndex++
			if preview && !selection.selected[pane.Key] {
				continue
			}
			kind, name := pane.Agent, pane.Key
			if kind == "" {
				kind, name = "shell", "shell"
			}
			paneNode := treeNode{
				Focused: !preview && paneNodeIndex == m.inspectCursor,
				Label:   icon(kind, pane.Title) + " " + styTreeLabel.Render(name),
			}
			if preview {
				paneNode.Metadata = []string{treeNeutral(providerDisplay(pane.Agent, pane.Env))}
				tabNode.Children = append(tabNode.Children, paneNode)
				continue
			}
			state := states[pane.Key]
			if allowed != nil && !allowed[pane.Key] {
				paneNode.Marker = styDim.Render("·")
				paneNode.Metadata = []string{treeNeutral("topology context")}
			} else if state.Availability == planner.Live {
				paneNode.Marker = styOK.Render("●")
				paneNode.Metadata = []string{treeLive("live"), treeNeutral(providerDisplay(pane.Agent, pane.Env))}
				if len(state.Drift) > 0 {
					paneNode.Metadata = append(paneNode.Metadata, treeWarning("env drift"))
				}
			} else {
				paneNode.Marker = styDim.Render("○")
				if selection.selected[pane.Key] {
					paneNode.Marker = styTitle.Render("◆")
				}
				paneNode.Metadata = []string{treeMissing("missing"), treeNeutral(providerDisplay(pane.Agent, pane.Env))}
			}
			tabNode.Children = append(tabNode.Children, paneNode)
		}
		if preview && selectedCount == 0 {
			continue
		}
		nodes = append(nodes, tabNode)
	}
	if len(nodes) == 0 {
		return []string{styDim.Render("Nothing selected from this workspace target.")}
	}
	return renderTree(nodes, treeOptions{Controls: !preview, Width: m.contentWidth()})
}

func (m *model) inspectorView() string {
	selection := m.workspacePlan[m.inspectTarget.key]
	selected, total, liveCount := selectedPaneCount(selection, m.live)
	var out []string
	if m.inspectPreview {
		out = append(out, styTitle.Render("SELECTED TOPOLOGY"),
			treeMetadata(treeNeutral(fmt.Sprintf("%d/%d selected", selected, total)), treeNeutral("branches compacted")), "")
		out = append(out, m.inspectorTreeLines(true)...)
		return m.scrollViewport(strings.Join(out, "\n"), -1, 3, &m.inspectScroll)
	}
	summary := []string{
		treeNeutral(snapshotName(m.inspectTarget.snapshot)),
		treeNeutral(fmt.Sprintf("%d/%d selected", selected, total)),
	}
	if liveCount > 0 {
		summary = append(summary, treeLive(fmt.Sprintf("%d live", liveCount)))
	}
	out = append(out, styTitle.Render("SELECT TABS / PANES"), treeMetadata(summary...), "")
	out = append(out, m.inspectorTreeLines(false)...)
	return m.scrollViewport(strings.Join(out, "\n"), 3+m.inspectCursor, 3, &m.inspectScroll)
}

func (m *model) plannerView() string {
	available := m.contentWidth()
	m.compileRestorationPlan()
	selected := m.selectedWorkspaceTargets()
	operationCount := 0
	if m.compiled != nil {
		operationCount = len(m.compiled.Operations)
	}

	showPlan := len(selected) > 0
	split := showPlan && available >= 91
	leftWidth, rightWidth := available, available
	if split {
		leftWidth = max(42, min(available*44/100, available-49))
		rightWidth = available - leftWidth - 3
		if rightWidth < 46 {
			split = false
			leftWidth, rightWidth = available, available
		}
	}

	left := []string{styTitle.Render("WORKSPACES / TARGETS"), ""}
	cursorLine := -1
	lastWorkspace := ""
	for index, target := range m.targets {
		stats := m.collectPlannerTargetStats(target)
		workspaceMissing := stats.workspaceMissing()
		if target.key != lastWorkspace {
			if lastWorkspace != "" {
				left = append(left, "")
			}
			left = append(left, plannerWorkspaceHeading(target.key, leftWidth, workspaceMissing))
			lastWorkspace = target.key
		}
		marker := styDim.Render("○")
		if planned, ok := m.workspacePlan[target.key]; ok && planned.target.path == target.path {
			marker = selectionMarker(planned, m.live)
		}
		badge := plannerTargetBadge(target, m.live)
		detailLine := plannerTargetDetails(target, stats)

		nameBudget := max(8, leftWidth-ansi.StringWidth(marker)-ansi.StringWidth(badge)-2)
		targetLine := marker + " " + styTreeLabel.Render(fitLine(snapshotName(target.snapshot), nameBudget)) + badge
		inline := ansi.StringWidth(targetLine)+ansi.StringWidth(detailLine)+2 <= max(1, leftWidth-2)
		if inline {
			targetLine += "  " + detailLine
		}
		if index == m.plannerCursor {
			cursorLine = len(left)
			targetLine = highlightLine(targetLine, leftWidth)
		} else {
			targetLine = "  " + fitLine(targetLine, max(1, leftWidth-2))
		}
		left = append(left, targetLine)
		if !inline {
			left = append(left, "    "+fitLine(detailLine, max(1, leftWidth-4)))
		}
	}
	if len(m.targets) == 0 {
		left = append(left, styDim.Render("No workspace targets in the latest snapshots."))
	}

	if !showPlan {
		if m.live == nil {
			left = append(left, "", styWarn.Render("Live topology unavailable."),
				styDim.Render("Press r to refresh before selecting or restoring."))
		}
		return m.plannerViewport(strings.Join(fitLines(left, available), "\n"), cursorLine)
	}

	right := []string{styTitle.Render("RESTORATION PLAN"),
		styDim.Render(fmt.Sprintf("%d %s · %d additive %s", len(selected), plural(len(selected), "workspace"),
			operationCount, plural(operationCount, "operation"))), ""}
	if m.live == nil {
		right = append(right, styWarn.Render("Live topology unavailable."),
			styDim.Render("Press r to refresh before selecting or restoring."))
	}
	var workspaceNodes []treeNode
	for _, selection := range selected {
		target := selection.target
		workspaceNode := treeNode{
			Label: styTitle.Render(target.key),
			Metadata: []string{
				treeNeutral(snapshotName(target.snapshot)),
				treeNeutral(relTime(target.snapshot.CreatedAt.Local())),
			},
		}
		for _, tab := range target.workspace.Tabs {
			selectedCount := 0
			for _, pane := range tab.Panes {
				if selection.selected[pane.Key] {
					selectedCount++
				}
			}
			if selectedCount == 0 {
				continue
			}
			tabName := tab.Label
			if tabName == "" {
				tabName = tab.ID
			}
			tabNode := treeNode{
				Label:    styTreeLabel.Render(tabName),
				Metadata: []string{treeNeutral(filteredLayoutLabel(tab, selection.selected))},
			}
			for _, pane := range tab.Panes {
				if !selection.selected[pane.Key] {
					continue
				}
				kind, name := pane.Agent, pane.Key
				if kind == "" {
					kind, name = "shell", "shell"
				}
				tabNode.Children = append(tabNode.Children, treeNode{
					Label: icon(kind, pane.Title) + " " + styTreeLabel.Render(name),
					Metadata: []string{
						treeAdded("add"),
						treeNeutral(providerDisplay(pane.Agent, pane.Env)),
					},
				})
			}
			workspaceNode.Children = append(workspaceNode.Children, tabNode)
		}
		workspaceNodes = append(workspaceNodes, workspaceNode)
	}
	right = append(right, renderTree(workspaceNodes, treeOptions{Width: rightWidth})...)

	if !split {
		rendered := strings.Join(fitLines(left, available), "\n") + "\n\n" + strings.Join(fitLines(right, available), "\n")
		return m.plannerViewport(rendered, cursorLine)
	}
	// Each column is scrolled on its own offset and rendered to the same fixed
	// height before they are joined. Scrolling the joined block instead made the
	// picker cursor drag the plan tree with it, so moving through targets on the
	// left silently reframed the tree on the right.
	height := m.viewportHeight()
	leftLines := m.scrollLines(left, cursorLine, 2, height, leftWidth, &m.plannerScroll)
	rightLines := m.scrollLines(right, -1, 3, height, rightWidth, &m.plannerTreeScroll)
	return joinColumns(leftLines, rightLines, leftWidth, rightWidth)
}

func topologyStyle(change planner.Change) lipgloss.Style {
	switch change {
	case planner.Added:
		return styOK
	case planner.Expanded:
		return styWarn
	default:
		return styDim
	}
}

func topologyChangeMetadata(change planner.Change) []string {
	switch change {
	case planner.Added:
		return []string{treeAdded("added")}
	case planner.Expanded:
		return []string{treeExpanded("expanded")}
	default:
		return nil
	}
}

func topologyLines(topology planner.Topology, width int) []string {
	if len(topology.Workspaces) == 0 {
		return []string{styDim.Render("(empty session)")}
	}
	var workspaceNodes []treeNode
	for _, workspace := range topology.Workspaces {
		workspaceNode := treeNode{
			Label:    topologyStyle(workspace.Change).Bold(true).Render(workspace.Key),
			Metadata: topologyChangeMetadata(workspace.Change),
		}
		for _, tab := range workspace.Tabs {
			tabNode := treeNode{
				Label:    topologyStyle(tab.Change).Bold(true).Render(tab.Key),
				Metadata: topologyChangeMetadata(tab.Change),
			}
			for _, pane := range tab.Panes {
				kind, name := pane.Pane.Agent, pane.Key
				if kind == "" {
					kind, name = "shell", "shell"
				}
				metadata := topologyChangeMetadata(pane.Change)
				metadata = append(metadata, treeNeutral(providerDisplay(pane.Pane.Agent, pane.Pane.Env)))
				tabNode.Children = append(tabNode.Children, treeNode{
					Label:    topologyStyle(pane.Change).Bold(true).Render(icon(kind, pane.Pane.Title) + " " + name),
					Metadata: metadata,
				})
			}
			workspaceNode.Children = append(workspaceNode.Children, tabNode)
		}
		workspaceNodes = append(workspaceNodes, workspaceNode)
	}
	return renderTree(workspaceNodes, treeOptions{Width: width})
}

func (m *model) restorationConfirmationBody() string {
	m.compileRestorationPlan()
	if m.compiled == nil {
		return styBad.Render("No restoration plan is available.")
	}
	available := max(40, m.contentWidth())
	body := ""
	if available >= 90 {
		leftWidth := (available - 3) / 2
		rightWidth := available - leftWidth - 3
		before := append([]string{styTitle.Render("BEFORE")}, topologyLines(m.compiled.Before, leftWidth)...)
		after := append([]string{styTitle.Render("AFTER")}, topologyLines(m.compiled.After, rightWidth)...)
		body = joinColumns(before, after, leftWidth, rightWidth)
	} else {
		before := append([]string{styTitle.Render("BEFORE")}, topologyLines(m.compiled.Before, available)...)
		after := append([]string{styTitle.Render("AFTER")}, topologyLines(m.compiled.After, available)...)
		body = strings.Join(fitLines(before, available), "\n") + "\n\n" + strings.Join(fitLines(after, available), "\n")
	}
	body += "\n\n" + styTitle.Render(fmt.Sprintf("%d ADDITIVE OPERATIONS", len(m.compiled.Operations)))
	for _, operation := range m.compiled.Operations {
		body += "\n" + styOK.Render("+ "+operation.Pane.Key) + styDim.Render(" → "+operation.WorkspaceKey+" / "+operation.TabKey+" ["+operation.Placement.Description()+"]")
	}
	for _, diagnostic := range m.compiled.Diagnostics {
		body += "\n" + styWarn.Render("! "+diagnostic)
	}
	body += "\n\n" + styDim.Render("Execution only adds missing panes. Existing panes are never closed or replaced.")
	return body
}

func (m *model) planCounts() (selected, actionable, healthy, shells int) {
	if m.plan == nil || m.plan.plan == nil {
		return
	}
	for i, pane := range m.plan.plan.Panes {
		switch pane.Action {
		case resume.Replace, resume.Relaunch, resume.Resurrect:
			actionable++
			if m.plan.sel[i] {
				selected++
			}
		case resume.KeepNative:
			healthy++
		case resume.ShellKeep:
			shells++
		}
	}
	return
}

func (m *model) restorationAgents() []string {
	if m.plan == nil || m.plan.snap == nil {
		return nil
	}
	var agents []string
	if m.plan.plan == nil {
		for _, pane := range m.plan.snap.AgentPanes() {
			agents = append(agents, pane.Key)
		}
		return agents
	}
	for i, pane := range m.plan.plan.Panes {
		if pane.Manifest.Agent != "" && m.plan.sel[i] {
			agents = append(agents, pane.Manifest.Key)
		}
	}
	return agents
}

func (m *model) previewPaneCount() int {
	if m.plan == nil || m.plan.snap == nil {
		return 0
	}
	count := 0
	for _, workspace := range m.plan.snap.Workspaces {
		for _, tab := range workspace.Tabs {
			count += len(tab.Panes)
		}
	}
	return count
}

// preview renders the target layout: which panes get restored and which
// stay as they are, one tree per workspace.
func (m *model) previewLines() []string {
	if m.plan == nil || m.plan.snap == nil {
		return nil
	}
	type effect struct {
		selected bool
		action   resume.Action
		reason   string
	}
	effects := map[string]effect{}
	if m.plan.plan != nil {
		for i, pane := range m.plan.plan.Panes {
			effects[pane.Manifest.Key] = effect{selected: m.plan.sel[i], action: pane.Action, reason: pane.Reason}
		}
	}
	type meta struct {
		key        string
		mark       string
		label      string
		style      lipgloss.Style
		reason     string
		replaysEnv bool
	}
	paneMeta := func(pane manifest.Pane) meta {
		if pane.Agent == "" {
			return meta{key: "preserve", mark: "·", label: "PRESERVE", style: styDim, reason: "shell stays at its captured working directory"}
		}
		e := effects[pane.Key]
		if m.plan.plan == nil {
			e = effect{selected: true, action: resume.Resurrect, reason: "session is stopped"}
		}
		switch {
		case e.action == resume.KeepNative:
			return meta{key: "unchanged", mark: "●", label: actionLabel(e.action), style: styOK, reason: "live environment already matches this restoration target"}
		case !e.selected:
			return meta{key: "skipped", mark: "○", label: "SKIPPED", style: styDim, reason: "this pane is excluded from restoration"}
		case e.action == resume.Replace:
			return meta{key: "restart", mark: "●", label: actionLabel(e.action), style: styBad, reason: e.reason, replaysEnv: true}
		case e.action == resume.Relaunch:
			return meta{key: "fresh", mark: "●", label: actionLabel(e.action), style: styWarn, reason: e.reason, replaysEnv: true}
		case e.action == resume.Resurrect:
			return meta{key: "restore", mark: "●", label: actionLabel(e.action), style: styNice, reason: e.reason, replaysEnv: true}
		default:
			return meta{key: "unchanged", mark: "●", label: "UNCHANGED", style: styOK, reason: "no change required"}
		}
	}

	present := map[string]bool{}
	var out []string
	paneCursor := 0
	selectedDetail := ""
	renderPane := func(prefix, branch, tabName string, pane manifest.Pane, collapsed bool) {
		mta := paneMeta(pane)
		present[mta.key] = true
		kind := pane.Agent
		if kind == "" {
			kind = "shell"
		}
		provider := strategy.ProviderLabel(pane.Agent, pane.Env)
		who := pane.Key
		if pane.Agent == "" {
			who = "shell"
		} else if provider != "" && provider != kind {
			who += styDim.Render(" · " + provider)
		}
		cursor := " "
		if paneCursor == m.previewCursor {
			cursor = styTitle.Render("›")
			reason := mta.reason
			if reason == "" {
				reason = "no additional action details"
			}
			selectedDetail = mta.style.Render(mta.label) + styDim.Render(" — "+reason)
			if mta.replaysEnv {
				suffix := "captured environment will be replayed"
				if mta.key == "restart" {
					suffix = "start the corrected pane, then close the current one"
				}
				selectedDetail += styDim.Render(" · " + suffix)
			}
		}
		tabSuffix := ""
		if collapsed {
			tabSuffix = styDim.Render("  " + clipLabel(tabName, 18))
		}
		out = append(out, fmt.Sprintf("  %s%s %s %s %s %s%s", prefix, branch, cursor,
			mta.style.Render(mta.mark), icon(kind, pane.Title), who, tabSuffix))
		paneCursor++
	}

	for _, workspace := range m.plan.snap.Workspaces {
		label := workspace.Label
		if label == "" {
			label = workspace.ID
		}
		paneCount := 0
		for _, tab := range workspace.Tabs {
			paneCount += len(tab.Panes)
		}
		out = append(out, styTitle.Render("WORKSPACE ")+label+
			styDim.Render(fmt.Sprintf(" · %d %s · %d %s", len(workspace.Tabs), plural(len(workspace.Tabs), "tab"),
				paneCount, plural(paneCount, "pane"))))
		for tabIndex, tab := range workspace.Tabs {
			lastTab := tabIndex == len(workspace.Tabs)-1
			tabBranch, childPrefix := "├─", "│  "
			if lastTab {
				tabBranch, childPrefix = "└─", "   "
			}
			tabName := tab.Label
			if tabName == "" {
				tabName = tab.ID
			}
			if len(tab.Panes) == 1 {
				renderPane("", tabBranch, tabName, tab.Panes[0], true)
				continue
			}
			out = append(out, "  "+tabBranch+" "+styDim.Render(clipLabel(tabName, 18)))
			for paneIndex, pane := range tab.Panes {
				paneBranch := "├─"
				if paneIndex == len(tab.Panes)-1 {
					paneBranch = "└─"
				}
				renderPane(childPrefix, paneBranch, "", pane, false)
			}
		}
		out = append(out, "")
	}
	if selectedDetail != "" {
		out = append(out, "  "+selectedDetail)
	}

	type legendEntry struct {
		key, label, mark string
		style            lipgloss.Style
	}
	entries := []legendEntry{
		{key: "restart", label: "restart", mark: "●", style: styBad},
		{key: "fresh", label: "start fresh", mark: "●", style: styWarn},
		{key: "restore", label: "restore", mark: "●", style: styNice},
		{key: "unchanged", label: "unchanged", mark: "●", style: styOK},
		{key: "skipped", label: "skipped", mark: "○", style: styDim},
		{key: "preserve", label: "shell", mark: "·", style: styDim},
	}
	var legend []string
	for _, entry := range entries {
		if present[entry.key] {
			legend = append(legend, entry.style.Render(entry.mark)+styDim.Render(" "+entry.label))
		}
	}
	if len(legend) > 0 {
		out = append([]string{strings.Join(legend, "  "), ""}, out...)
	}
	return out
}

// ---- chrome -------------------------------------------------------------

func (m *model) title() string {
	base := styTitle.Render("herdr-resurrect")
	if m.namingCapture {
		return base + styDim.Render("  › name capture")
	}
	if m.confirm == "archive" {
		page := "review capture & stop"
		if m.archiveReused {
			page = "snapshot reused › confirm stop"
		} else if m.archivePreSaved {
			page = "session captured › confirm stop"
		}
		return base + styDim.Render("  › "+m.cur.name+" › "+page)
	}
	if m.confirm == "restore" && (m.mode == viewSnapshots || m.mode == viewInspect) {
		return base + styDim.Render("  › "+m.cur.name+" › review additive restoration")
	}
	if m.confirm == "relaunch-current" {
		return base + styDim.Render("  › current agent › confirm relaunch")
	}
	switch m.mode {
	case viewSessions:
		return base + styDim.Render("  › sessions")
	case viewSnapshots:
		return base + styDim.Render("  › "+m.cur.name+" › workspace planner")
	case viewInspect:
		page := "tabs / panes"
		if m.inspectPreview {
			page = "selected topology"
		}
		return base + styDim.Render("  › "+m.cur.name+" › "+m.inspectTarget.key+" › "+page)
	case viewCapture:
		return base + styDim.Render("  › "+m.cur.name+" › capture live panes")
	default:
		page := "restoration plan"
		if m.confirm == "restore" {
			page = "confirm restoration"
		} else if m.preview {
			page = "planned effects"
		}
		return base + styDim.Render("  › "+m.cur.name+" › "+page)
	}
}

func (m *model) currentSessionBanner() string {
	name := invokingSessionName()
	if name == "" {
		return ""
	}
	status := styWarn.Render("stopped")
	var row *sessionRow
	for i := range m.sessions {
		if m.sessions[i].name == name {
			row = &m.sessions[i]
			if row.running {
				status = styOK.Render("running")
			}
			break
		}
	}
	metadata := []string{}
	if workspace := invokingWorkspaceID(); workspace != "" {
		metadata = append(metadata, "workspace "+workspace)
	}
	if row != nil {
		metadata = append(metadata, fmt.Sprintf("%d %s", len(row.snaps), plural(len(row.snaps), "snapshot")))
		if !row.activity.LatestFullAt.IsZero() {
			metadata = append(metadata, "full snapshot "+relTime(row.activity.LatestFullAt.Local()))
		}
	}
	header := styTitle.Render("CURRENT SESSION") + styDim.Render(" · ") + name + "  " + status +
		styDim.Render("  [Press Shift-R to restart current agent]")
	if len(metadata) == 0 {
		return header
	}
	return header + "\n" + styDim.Render(strings.Join(metadata, "  · "))
}

func (m *model) banner() string {
	if m.mode == viewSessions && m.confirm == "" {
		return m.currentSessionBanner()
	}
	if m.confirm != "" || m.mode != viewPlan {
		return ""
	}
	if m.plan == nil {
		if m.err != nil {
			return styBad.Render(m.err.Error())
		}
		return m.spin.View() + styDim.Render(" waiting for the session to settle, then comparing live panes…")
	}
	if m.plan.plan == nil {
		if os.Getenv("HERDR_ENV") == "1" {
			return styWarn.Render("session stopped") + styDim.Render(" · restoration can boot it and replay the captured environment")
		}
		return styWarn.Render("session stopped") + styDim.Render(" · attach it in Herdr, then refresh before restoring")
	}
	selected, actionable, healthy, shells := m.planCounts()
	if actionable == 0 {
		return styOK.Render("running & healthy") + styDim.Render(fmt.Sprintf(" · %d unchanged · %d %s preserved", healthy, shells, plural(shells, "shell")))
	}
	return styOK.Render("running") + styDim.Render(fmt.Sprintf(" · %d/%d repairs selected · %d unchanged · %d %s preserved",
		selected, actionable, healthy, shells, plural(shells, "shell")))
}

// restoreHints is the two-step path to a restoration, spelled out wherever a
// selection can be made. The keys live on different screens — R opens the
// review, y confirms it — and naming only the first one left readers who had
// just selected their sessions with no visible way to finish.
func restoreHints() []hintItem {
	return []hintItem{{"R", "review plan"}, {"\u21b3 y", "confirm restore"}}
}

func (m *model) footer() string {
	// Modal prompts keep the single-line form: they offer two or three keys and
	// a grid there is scaffolding around nothing.
	if m.namingCapture {
		if m.captureLive != nil {
			return renderHints(hintItem{"enter", "capture"}, hintItem{"ctrl+x", "capture & stop"}, hintItem{"esc", "cancel"})
		}
		return renderHints(hintItem{"enter", "capture"}, hintItem{"esc", "cancel"})
	}
	if m.confirm == "restore" {
		return renderHints(hintItem{"j/k", "scroll"}, hintItem{"y", "confirm restoration"}, hintItem{"esc", "cancel"})
	}
	if m.confirm == "relaunch-current" {
		if m.currentRelaunch != nil && resume.RestartSupport(*m.currentRelaunch) != nil {
			return renderHints(hintItem{"esc", "back"})
		}
		return renderHints(hintItem{"y", "restart current agent"}, hintItem{"esc", "keep agent running"})
	}
	width := m.contentWidth()
	if m.confirm == "archive" {
		preview := hintItem{"p", "preview full session"}
		if m.archivePreview {
			preview = hintItem{"p", "collapse session"}
		}
		stop := hintItem{"y", "capture & stop session"}
		if m.archivePreSaved {
			stop = hintItem{"y", "stop captured session"}
		}
		return renderHintGroups(width,
			hintGroup{"VIEW", []hintItem{preview, {"j/k", "scroll"}}},
			hintGroup{"CAPTURE", []hintItem{{"C", "capture fresh"}}},
			hintGroup{"CONFIRM", []hintItem{stop, {"esc", "keep running"}}},
		)
	}
	switch m.mode {
	case viewSessions:
		return renderHintGroups(width,
			hintGroup{"MOVE", []hintItem{{"j/k", "move"}, {"enter/l", "open"}, {"/", "filter"}, {"q", "quit"}}},
			hintGroup{"CAPTURE", []hintItem{{"c", "capture"}, {"C", "all sessions"}, {"x", "capture & stop"}}},
			hintGroup{"AGENT", []hintItem{{"R", "relaunch current"}}},
		)
	case viewSnapshots:
		return renderHintGroups(width,
			hintGroup{"MOVE", []hintItem{{"j/k", "move target"}, {"h", "back"}, {"r", "refresh"}}},
			hintGroup{"SELECT", []hintItem{{"space/tab", "select missing"}, {"l", "inspect subset"}, {"backspace", "clear"}}},
			hintGroup{"CAPTURE", []hintItem{{"c", "capture subset"}, {"C", "capture all"}, {"x", "capture & stop"}}},
			hintGroup{"RESTORE", restoreHints()},
			hintGroup{"PLAN TREE", []hintItem{{"J/K", "scroll plan"}}},
		)
	case viewInspect:
		if m.inspectPreview {
			return renderHintGroups(width,
				hintGroup{"MOVE", []hintItem{{"j/k", "scroll"}, {"h", "keep & back"}}},
				hintGroup{"SELECT", []hintItem{{"p", "selection"}, {"backspace", "clear"}}},
				hintGroup{"CAPTURE", []hintItem{{"x", "capture & stop"}}},
				hintGroup{"RESTORE", restoreHints()},
			)
		}
		return renderHintGroups(width,
			hintGroup{"MOVE", []hintItem{{"j/k", "move"}, {"h", "keep & back"}}},
			hintGroup{"SELECT", []hintItem{{"space/tab", "toggle"}, {"a", "all missing"}, {"p", "preview"}, {"backspace", "clear"}}},
			hintGroup{"CAPTURE", []hintItem{{"c", "capture live"}, {"x", "capture & stop"}}},
			hintGroup{"RESTORE", restoreHints()},
		)
	case viewCapture:
		return renderHintGroups(width,
			hintGroup{"MOVE", []hintItem{{"j/k", "move"}, {"h", "cancel"}}},
			hintGroup{"SELECT", []hintItem{{"space/tab", "toggle"}, {"a", "all"}, {"backspace", "clear"}}},
			hintGroup{"CAPTURE", []hintItem{{"enter", "name capture"}, {"x", "capture & stop"}}},
		)
	default:
		if m.plan == nil {
			return renderHints(hintItem{"h", "back"}, hintItem{"r", "retry"})
		}
		if m.preview {
			return renderHintGroups(width,
				hintGroup{"MOVE", []hintItem{{"j/k", "move"}, {"h", "back"}}},
				hintGroup{"VIEW", []hintItem{{"p", "plan"}}},
				hintGroup{"RESTORE", []hintItem{{"y", "restore"}}},
			)
		}
		return renderHintGroups(width,
			hintGroup{"MOVE", []hintItem{{"j/k", "move"}, {"h", "back"}, {"r", "refresh"}}},
			hintGroup{"SELECT", []hintItem{{"space/tab", "toggle"}, {"a", "all repairs"}}},
			hintGroup{"VIEW", []hintItem{{"p", "preview"}}},
			hintGroup{"RESTORE", []hintItem{{"y", "restore"}}},
		)
	}
}

func (m *model) currentRelaunchConfirmationBody() string {
	if m.currentRelaunch == nil {
		return styBad.Render("Current agent is unavailable; refresh and review again.")
	}
	pane := m.currentRelaunch
	label := pane.Name
	if label == "" {
		label = pane.Key
	}
	body := styTitle.Render("CURRENT AGENT") + "\n\n" +
		icon(pane.Agent, pane.Title) + " " + label + styDim.Render(" · "+agentLabelOrNone(pane.Agent))
	if reason := resume.RestartSupport(*pane); reason != nil {
		return body + "\n\n" + styBad.Render("Restart is not available here.") + "\n" +
			styDim.Render(reason.Error()) + "\n\n" +
			styDim.Render("Restart only drives agent kinds herdr can detect and control.")
	}
	detail := styDim.Render(
		"This pane is replaced by a new one in its place, running the same\n" +
			"command and environment in a shell that reads your current config.\n" +
			"Scrollback in this pane is lost.")
	if settledCurrentAgent(pane.State) {
		return body + "\n\n" + styOK.Render("Current agent is idle — restart is safe.") + "\n" + detail
	}
	return body + "\n\n" + styBad.Render("Current agent is "+pane.State+" — restart will stop it.") + "\n" + detail +
		"\n" + styDim.Render("Confirm only if interrupting its current work is intended.")
}

func settledCurrentAgent(state string) bool {
	return state == "idle" || state == "done"
}

func (m *model) confirmationBody() string {
	if m.confirm == "relaunch-current" {
		return m.currentRelaunchConfirmationBody()
	}
	if m.confirm == "restore" && (m.mode == viewSnapshots || m.mode == viewInspect) {
		return m.restorationConfirmationBody()
	}
	if m.confirm == "archive" {
		return m.deletionConfirmationBody()
	}
	agents := m.restorationAgents()
	selected, _, _, _ := m.planCounts()
	if m.plan != nil && m.plan.plan == nil {
		selected = len(agents)
	}
	return styWarn.Render(fmt.Sprintf("Restore %d %s?", selected, plural(selected, "agent"))) + "\n\n" +
		strings.Join(agents, " · ") + "\n\n" +
		styDim.Render("Captured environment variables will be replayed generically. Affected live panes may be replaced.")
}

// View satisfies tea.Model. Runs inline (no alt screen): the brand strip
// printed before the program stays visible above the frame.
func (m *model) contentWidth() int {
	frameWidth := max(1, m.width-4)
	frame := lipgloss.NewStyle().Width(frameWidth).Padding(1, 2)
	return max(1, frameWidth-frame.GetHorizontalFrameSize())
}

func (m *model) View() tea.View {
	frameWidth := max(1, m.width-4)
	contentWidth := m.contentWidth()
	innerHeight := m.height
	if innerHeight < 1 {
		innerHeight = 1
	}
	content := lipgloss.NewStyle().
		Width(frameWidth).
		Height(innerHeight).
		Padding(1, 2).
		Render(fitBlock(m.render(), contentWidth))
	view := tea.NewView(content)
	view.AltScreen = true
	view.WindowTitle = "herdr-resurrect"
	return view
}

// syncListHeights keeps the embedded lists inside the same body budget the
// custom views use. The footer's height depends on the current mode, which
// changes without a resize event, so sizing the lists only on WindowSizeMsg
// would let them run under a taller footer and lose their last rows to
// pinFooter.
func (m *model) syncListHeights() {
	width, height := m.contentWidth(), m.viewportHeight()
	m.sessList.SetSize(width, max(1, height-3))
	m.snapList.SetSize(width, height)
	m.planList.SetSize(width, height)
}

func (m *model) render() string {
	m.syncListHeights()
	var b strings.Builder
	b.WriteString(m.title())
	b.WriteString("\n")
	if ban := m.banner(); ban != "" {
		b.WriteString(ban)
		b.WriteString("\n")
	}
	b.WriteString("\n")
	if m.namingCapture {
		b.WriteString(styTitle.Render("Name this capture"))
		b.WriteString("\n")
		b.WriteString(styDim.Render("This name stays with the layout as a durable restoration target."))
		b.WriteString("\n\n")
		b.WriteString(m.captureInput.View())
	} else if m.confirm != "" {
		body := m.confirmationBody()
		scroll := &m.confirmScroll
		if m.confirm == "archive" {
			scroll = &m.archiveScroll
		}
		b.WriteString(m.scrollViewport(body, -1, 0, scroll))
	} else {
		switch m.mode {
		case viewSessions:
			b.WriteString(m.sessList.View())
		case viewSnapshots:
			b.WriteString(m.plannerView())
		case viewInspect:
			b.WriteString(m.inspectorView())
		case viewCapture:
			b.WriteString(m.captureView())
		default:
			if m.preview {
				lines := m.previewLines()
				cursorLine := -1
				for index, line := range lines {
					if strings.Contains(line, "›") {
						cursorLine = index
						break
					}
				}
				b.WriteString(m.scrollViewport(strings.Join(lines, "\n"), cursorLine, 2, &m.previewScroll))
			} else if m.plan != nil && m.plan.plan != nil {
				b.WriteString(m.planList.View())
			} else if m.plan != nil && m.plan.plan == nil {
				agents, size, n := snapshotStats(m.plan.snap)
				b.WriteString(styDim.Render(fmt.Sprintf("Target contains %d %s · %s · %s transcripts",
					n, plural(n, "agent"), agents, humanBytes(size))))
				b.WriteString("\n")
			}
		}
	}
	if m.note != "" {
		b.WriteString("\n\n")
		b.WriteString(renderNote(m.note))
	}
	return m.pinFooter(strings.TrimRight(b.String(), "\n"), m.footer())
}

func renderNote(note string) string {
	if note == nothingToResurrectNote {
		return styBad.Render(note)
	}
	return styWarn.Render(note)
}

func (m *model) pinFooter(body, footer string) string {
	height := max(1, m.height-2)
	footerHeight := max(1, lipgloss.Height(footer))
	bodyHeight := max(1, height-footerHeight-1)
	lines := strings.Split(body, "\n")
	visible := lines[:min(len(lines), bodyHeight)]
	gap := max(1, height-len(visible)-footerHeight)
	return strings.Join(visible, "\n") + strings.Repeat("\n", gap) + footer
}

// ---- update -------------------------------------------------------------

func (m *model) Init() tea.Cmd { return tea.Batch(tea.RequestBackgroundColor, m.startupCmd) }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.setListBackground(msg.IsDark())
		return m, nil
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.syncListHeights()
		m.syncSessionList()
		return m, nil
	case spinner.TickMsg:
		if m.spinning {
			var cmd tea.Cmd
			m.spin, cmd = m.spin.Update(msg)
			return m, cmd
		}
		return m, nil
	case currentRelaunchMsg:
		m.spinning = false
		if msg.err != nil {
			m.currentRelaunch = nil
			m.note = "current-agent restart unavailable: " + msg.err.Error()
			return m, nil
		}
		m.currentRelaunch = &msg.pane
		m.note = ""
		m.confirm = "relaunch-current"
		m.confirmScroll = 0
		return m, nil
	case planMsg:
		m.spinning, m.plan, m.err = false, msg.pd, msg.err
		m.syncPlanList()
		return m, nil
	case archivePlanMsg:
		m.spinning = false
		m.err = msg.err
		if msg.err != nil {
			if msg.forced && m.archiveLive != nil {
				m.note = "fresh capture failed; existing stop plan retained: " + msg.err.Error()
				return m, nil
			}
			m.note = "capture-and-stop plan unavailable: " + msg.err.Error()
			return m, nil
		}
		m.archiveLive = msg.live
		m.archivePath = msg.path
		m.archivePreSaved = msg.saved
		m.archiveReused = msg.reused
		m.archivePreview = false
		m.archiveScroll = 0
		if msg.live != nil && msg.live.Name != "" {
			m.archiveName = msg.live.Name
		}
		m.note = ""
		m.confirm = "archive"
		return m, nil
	case captureLiveMsg:
		m.spinning = false
		m.captureLive = msg.live
		m.err = msg.err
		if msg.err != nil {
			m.note = "live topology unavailable: " + msg.err.Error()
			return m, nil
		}
		m.captureSelection = planner.SelectSnapshot(msg.live)
		m.captureCursor = 0
		m.captureScroll = 0
		m.note = ""
		return m, nil
	case plannerLiveMsg:
		m.spinning = false
		if msg.err != nil {
			m.err = msg.err
			m.live, m.compiled = nil, nil
			m.workspacePlan = map[string]workspaceSelection{}
			m.mode, m.inspectPreview, m.inspectCursor = viewSnapshots, false, -1
			m.note = "live topology unavailable; selection and execution disabled: " + msg.err.Error()
			return m, nil
		}
		m.err = nil
		m.note = ""
		m.live = msg.live
		for key, selection := range m.workspacePlan {
			states := planner.Analyze(selection.target.workspace, m.live)
			planner.RestrictSelection(selection.selected, targetAllowed(selection.target))
			planner.PruneLive(selection.selected, states)
			m.workspacePlan[key] = selection
		}
		m.compileRestorationPlan()
		if m.mode == viewInspect {
			nodes := inspectNodes(m.inspectTarget, m.live)
			if m.inspectCursor < 0 || m.inspectCursor >= len(nodes) || !nodes[m.inspectCursor].focusable {
				m.inspectCursor = firstFocusableNode(nodes)
			}
		}
		return m, nil
	case refreshedMsg:
		m.confirm = ""
		if msg.err != nil {
			m.note = "failed: " + msg.err.Error()
		} else {
			m.note = msg.note
		}
		currentSession := ""
		if m.cur != nil {
			currentSession = m.cur.name
		}
		m.refreshSessions()
		if currentSession != "" {
			for i := range m.sessions {
				if m.sessions[i].name == currentSession {
					m.cur = &m.sessions[i]
					break
				}
			}
		}
		if m.mode == viewSnapshots {
			if msg.err == nil {
				m.loadSnaps()
			}
			m.spinning = true
			return m, tea.Batch(loadPlannerLiveCmd(m.cur.name), m.spin.Tick)
		}
		if m.mode == viewPlan && m.plan != nil && msg.err == nil {
			m.plan, m.spinning, m.preview = nil, true, false
			return m, tea.Batch(loadPlanCmd(m.cur.name, m.curSnap), m.spin.Tick)
		}
		return m, nil
	case tea.KeyMsg:
		return m.key(msg)
	}
	if m.namingCapture {
		var cmd tea.Cmd
		m.captureInput, cmd = m.captureInput.Update(msg)
		return m, cmd
	}
	var cmd tea.Cmd
	switch m.mode {
	case viewSessions:
		m.sessList, cmd = m.sessList.Update(msg)
	case viewSnapshots:
		m.snapList, cmd = m.snapList.Update(msg)
	case viewPlan:
		if !m.preview && m.confirm == "" && m.plan != nil && m.plan.plan != nil {
			m.planList, cmd = m.planList.Update(msg)
		}
	}
	return m, cmd
}

func (m *model) reviewCurrentRelaunch() tea.Cmd {
	session, paneID := invokingSessionName(), invokingPaneID()
	if session == "" || paneID == "" {
		m.note = "current-agent relaunch requires an invoking Herdr pane"
		return nil
	}
	m.spinning = true
	m.currentRelaunch = nil
	m.note = "reading current agent launch state…"
	return tea.Batch(loadCurrentRelaunchCmd(session, paneID), m.spin.Tick)
}

func (m *model) reviewRestoration() {
	if m.spinning || m.live == nil {
		m.note = "wait for a current live topology before restoring"
		return
	}
	m.compileRestorationPlan()
	if m.compiled == nil || len(m.compiled.Operations) == 0 {
		m.note = "select at least one missing pane"
		return
	}
	m.confirm = "restore"
	m.confirmScroll = 0
}

func (m *model) key(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "ctrl+c" {
		return m, tea.Quit
	}
	for _, handler := range []func(tea.KeyMsg) keyResult{
		m.handleNamingKey,
		m.handleFilterKey,
		m.handleConfirmationKey,
		m.handleSnapshotKey,
		m.handleInspectKey,
		m.handleCaptureKey,
		m.handleLegacyPlanKey,
		m.handleGlobalKey,
	} {
		if result := handler(msg); result.handled {
			return result.model, result.cmd
		}
	}
	return m.updateActiveList(msg)
}

// digIn is enter/l: go one level deeper.
func (m *model) digIn() (tea.Model, tea.Cmd) {
	switch m.mode {
	case viewSessions:
		item, ok := m.sessList.SelectedItem().(sessionItem)
		if !ok {
			return m, nil
		}
		for i := range m.sessions {
			if m.sessions[i].name == item.row.name {
				m.cur = &m.sessions[i]
				break
			}
		}
		m.workspacePlan = map[string]workspaceSelection{}
		m.live, m.compiled = nil, nil
		m.plannerCursor = 0
		m.loadSnaps()
		m.mode = viewSnapshots
		m.spinning = true
		m.note = "reading live topology…"
		return m, tea.Batch(loadPlannerLiveCmd(m.cur.name), m.spin.Tick)
	case viewSnapshots:
		item, ok := m.snapList.SelectedItem().(snapshotItem)
		if !ok || item.row.err != nil {
			return m, nil
		}
		m.curSnap = item.row.path
		m.mode, m.plan, m.preview, m.spinning = viewPlan, nil, false, true
		m.planList.SetItems(nil)
		m.note = ""
		return m, tea.Batch(loadPlanCmd(m.cur.name, m.curSnap), m.spin.Tick)
	default:
		if m.plan != nil {
			m.preview = true
			m.previewCursor = 0
			m.previewScroll = 0
		}
		return m, nil
	}
}

// back is h: one level out. h at the top level does nothing (q quits).
func (m *model) back() (tea.Model, tea.Cmd) {
	switch m.mode {
	case viewInspect:
		m.mode = viewSnapshots
		m.inspectPreview = false
	case viewPlan:
		if m.preview {
			m.preview = false
			return m, nil
		}
		m.mode, m.plan = viewSnapshots, nil
	case viewSnapshots:
		m.mode, m.cur = viewSessions, nil
	}
	return m, nil
}

func (m *model) execCurrentRelaunch() (tea.Model, tea.Cmd) {
	if m.currentRelaunch == nil {
		m.confirm = ""
		m.note = "current agent is no longer available"
		return m, nil
	}
	session, paneID := invokingSessionName(), invokingPaneID()
	if session == "" || paneID == "" {
		m.confirm = ""
		m.note = "current-agent relaunch requires an invoking Herdr pane"
		return m, nil
	}
	expected := *m.currentRelaunch
	if reason := resume.RestartSupport(expected); reason != nil {
		m.confirm = ""
		m.currentRelaunch = nil
		m.note = "restart unavailable: " + reason.Error()
		return m, nil
	}
	m.confirm = ""
	m.currentRelaunch = nil
	m.spinning = true
	m.note = "relaunching current agent…"
	apply := func() tea.Msg {
		err := resume.RelaunchCurrentPane(session, paneID, expected)
		return refreshedMsg{err: err, note: "current agent relaunched"}
	}
	return m, tea.Batch(apply, m.spin.Tick)
}

func (m *model) execRestore() (tea.Model, tea.Cmd) {
	if m.mode == viewSnapshots || m.mode == viewInspect {
		m.compileRestorationPlan()
		if m.compiled == nil || len(m.compiled.Operations) == 0 {
			m.confirm = ""
			m.note = "select at least one missing pane"
			return m, nil
		}
		compiled := m.compiled
		m.confirm = ""
		m.mode, m.inspectPreview = viewSnapshots, false
		m.spinning = true
		m.note = fmt.Sprintf("restoring %d missing %s…", len(compiled.Operations), plural(len(compiled.Operations), "pane"))
		apply := func() tea.Msg {
			err := resume.ApplyCompiled(compiled)
			return refreshedMsg{err: err, note: "additive restoration complete"}
		}
		return m, tea.Batch(apply, m.spin.Tick)
	}
	agents := m.restorationAgents()
	total := 0
	if m.plan != nil && m.plan.plan != nil {
		for _, pane := range m.plan.plan.Panes {
			if pane.Manifest.Agent != "" {
				total++
			}
		}
	} else {
		total = len(agents)
	}
	if len(agents) == 0 {
		m.confirm = ""
		m.note = "select at least one repair (space)"
		return m, nil
	}
	self, err := os.Executable()
	if err != nil {
		m.confirm = ""
		m.note = err.Error()
		return m, nil
	}
	args := []string{"resume", "--session", m.cur.name, "--from", m.plan.path, "--yes"}
	if m.plan.plan != nil && len(agents) < total {
		for _, agent := range agents {
			args = append(args, "--agent", agent)
		}
	}
	m.confirm = ""
	m.note = "restoring " + strings.Join(agents, ", ") + "…"
	return m, tea.ExecProcess(exec.Command(self, args...), func(err error) tea.Msg {
		return refreshedMsg{err: err, note: "restoration complete"}
	})
}

func (m *model) execArchive() (tea.Model, tea.Cmd) {
	if m.cur == nil || !m.cur.running || m.archiveLive == nil {
		m.confirm = ""
		m.note = "selected session has no confirmed live deletion plan"
		return m, nil
	}
	name := m.cur.name
	planned, captureName, preSaved := m.archiveLive, m.archiveName, m.archivePreSaved
	m.confirm = ""
	m.mode, m.inspectPreview = viewSessions, false
	m.captureLive = nil
	m.captureSelection = nil
	m.archiveLive = nil
	m.archivePath = ""
	m.archivePreSaved = false
	m.archiveReused = false
	m.spinning = true
	m.note = "stopping " + name + "…"
	apply := func() tea.Msg {
		var err error
		if preSaved {
			err = archiveop.Stop(planned)
		} else {
			_, err = archiveop.Apply(planned, captureName, "")
		}
		return refreshedMsg{err: err, note: "captured and stopped " + name}
	}
	return m, tea.Batch(apply, m.spin.Tick)
}

// agentLabelOrNone keeps the confirmation readable for a pane herdr does not
// recognize as an agent, where Agent is empty by definition.
func agentLabelOrNone(agent string) string {
	if agent == "" {
		return "no agent"
	}
	return agent
}

package window

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/wloophq/wloop/internal/brand"
)

// The cockpit routes the floating widget's two windows load: the tab, which
// carries the counts, and the panel beside it, which shows the queue or a
// peek.
const (
	FloatTabRoute   = "/float/tab"
	FloatPanelRoute = "/float/panel"
)

// The windows of the floating widget, as a FloatMessage names its sender.
const (
	FloatTab   = "tab"
	FloatPanel = "panel"
)

// Rect is a frame in points, its origin at the top left of the main screen
// and Y growing down.
type Rect struct{ X, Y, W, H float64 }

func (r Rect) right() float64  { return r.X + r.W }
func (r Rect) bottom() float64 { return r.Y + r.H }

// Contains says whether p is in r.
func (r Rect) Contains(p Point) bool {
	return p.X >= r.X && p.X < r.right() && p.Y >= r.Y && p.Y < r.bottom()
}

// Point is a point of the screens, in the coordinates of a Rect.
type Point struct{ X, Y float64 }

// Screen is a screen's frame and its visible frame, without the menu bar and
// the Dock.
type Screen struct{ Frame, Visible Rect }

// FloatPlace is what the tab's page needs of its placement: the edge it is
// docked on, which stands it upright, "" when free, and the filter of the
// queue it counts.
type FloatPlace struct {
	Edge   string
	Filter FloatFilter
}

// PanelPlace is what the panel's page is told to show: its Mode, "" to
// close, the Item to open on or peek at by its key ("" keeps the current
// one), the Side of the tab it sits on, the room it may fill there, the Free
// corner that moves as its size changes, the Size the person chose for the
// full panel, and the filter of the queue it shows.
type PanelPlace struct {
	Mode, Item, Side string
	MaxW, MaxH       float64
	Free             string
	Size             PanelSize
	Filter           FloatFilter
}

// PanelSize is the size the person gave the full panel: its width, and the
// height it may grow to with its content; a zero side is the page's default.
// The page keeps it inside the room it has, so it may exceed it.
type PanelSize struct {
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// FloatFilter narrows the queue the floating widget shows: Q is a lens query,
// as the cockpit's q, and Kinds the decision kinds it keeps, every kind when
// none.
type FloatFilter struct {
	Q     string   `json:"q"`
	Kinds []string `json:"kinds,omitempty"`
}

// On says whether f narrows the queue.
func (f FloatFilter) On() bool { return f.Q != "" || len(f.Kinds) > 0 }

// clean is f without the spaces around its query and without empty or
// repeated kinds.
func (f FloatFilter) clean() FloatFilter {
	out := FloatFilter{Q: strings.TrimSpace(f.Q)}
	for _, k := range f.Kinds {
		if k = strings.TrimSpace(k); k != "" && !slices.Contains(out.Kinds, k) {
			out.Kinds = append(out.Kinds, k)
		}
	}
	return out
}

func (f FloatFilter) equal(o FloatFilter) bool { return f.Q == o.Q && slices.Equal(f.Kinds, o.Kinds) }

// FloatBridge is the global each float page exposes for the host to call.
var FloatBridge = brand.Command + "Float"

// overlap is the area r and o share.
func (r Rect) overlap(o Rect) float64 {
	w := min(r.right(), o.right()) - max(r.X, o.X)
	h := min(r.bottom(), o.bottom()) - max(r.Y, o.Y)
	if w <= 0 || h <= 0 {
		return 0
	}
	return w * h
}

// The edges the tab docks on, and the corners it is anchored at.
const (
	EdgeLeft          = "left"
	EdgeRight         = "right"
	CornerTopLeft     = "tl"
	CornerTopRight    = "tr"
	CornerBottomLeft  = "bl"
	CornerBottomRight = "br"
)

// FloatPlacement is where the person left the float: docked on an Edge of
// its screen or free, and the point of its anchor Corner, which stays put as
// the page resizes the frame.
type FloatPlacement struct {
	Edge   string  `json:"edge,omitempty"`
	Corner string  `json:"corner"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	W      float64 `json:"w"`
	H      float64 `json:"h"`
}

func (p FloatPlacement) valid() bool {
	switch p.Corner {
	case CornerTopLeft, CornerTopRight, CornerBottomLeft, CornerBottomRight:
	default:
		return false
	}
	return p.Edge == "" || p.Edge == EdgeLeft || p.Edge == EdgeRight
}

func (p FloatPlacement) frame() Rect {
	r := Rect{X: p.X, Y: p.Y, W: p.W, H: p.H}
	if strings.HasSuffix(p.Corner, "r") {
		r.X -= p.W
	}
	if strings.HasPrefix(p.Corner, "b") {
		r.Y -= p.H
	}
	return r
}

// snapDistance is how near an edge a dropped float docks on it.
const snapDistance = 16

// screenOf is the visible frame of the screen whose frame holds most of r,
// the main screen's (the first) when no screen holds any of it.
func screenOf(r Rect, screens []Screen) Rect {
	best, most := screens[0], 0.0
	for _, s := range screens {
		if a := r.overlap(s.Frame); a > most {
			best, most = s, a
		}
	}
	return best.Visible
}

// ClampToScreens is the frame p puts the float in: on the screen holding it,
// or on the main screen, the first of screens, when that screen is gone; no
// larger than that screen's visible frame, flush with its docked edge, and
// inside the visible frame.
func ClampToScreens(p FloatPlacement, screens []Screen) Rect {
	if len(screens) == 0 {
		return p.frame()
	}
	s := screenOf(p.frame(), screens)
	p.W, p.H = min(p.W, s.W), min(p.H, s.H)
	r := p.frame()
	switch p.Edge {
	case EdgeLeft:
		r.X = s.X
	case EdgeRight:
		r.X = s.right() - r.W
	}
	r.X = max(min(r.X, s.right()-r.W), s.X)
	r.Y = max(min(r.Y, s.bottom()-r.H), s.Y)
	return r
}

// PlacementOf is the placement of a frame the person dropped: docked on the
// edge it was dropped near, anchored at the corner of its screen's quarter,
// so the tab grows toward the screen's middle as its counts widen it.
func PlacementOf(frame Rect, screens []Screen) FloatPlacement {
	p := FloatPlacement{W: frame.W, H: frame.H}
	if len(screens) == 0 {
		p.Corner, p.X, p.Y = CornerTopLeft, frame.X, frame.Y
		return p
	}
	s := screenOf(frame, screens)
	switch {
	case frame.X-s.X <= snapDistance:
		p.Edge = EdgeLeft
	case s.right()-frame.right() <= snapDistance:
		p.Edge = EdgeRight
	}
	vertical, horizontal := "t", "l"
	if frame.Y+frame.H/2 >= s.Y+s.H/2 {
		vertical = "b"
	}
	if p.Edge == EdgeRight || p.Edge == "" && frame.X+frame.W/2 >= s.X+s.W/2 {
		horizontal = "r"
	}
	p.Corner = vertical + horizontal
	p.X, p.Y = frame.X, frame.Y
	if horizontal == "r" {
		p.X = frame.right()
	}
	if vertical == "b" {
		p.Y = frame.bottom()
	}
	switch p.Edge {
	case EdgeLeft:
		p.X = s.X
	case EdgeRight:
		p.X = s.right()
	}
	return p
}

// The sides of the tab the panel goes on.
const (
	SideLeft  = "left"
	SideRight = "right"
	SideAbove = "above"
	SideBelow = "below"
)

// PanelRoom is the side of the tab the panel goes on and the part of the
// tab's screen's visible frame it may fill there: away from a docked edge,
// or below or above a free tab, whichever has more room. It depends on the
// tab alone, so the panel's page can be bounded by it before it draws.
func PanelRoom(tab Rect, edge string, screens []Screen) (side string, room Rect) {
	s := tab
	if len(screens) > 0 {
		s = screenOf(tab, screens)
	}
	room = s
	switch {
	case edge == EdgeLeft:
		side, room.X = SideRight, tab.right()
		room.W = s.right() - room.X
	case edge == EdgeRight:
		side, room.W = SideLeft, tab.X-s.X
	case s.bottom()-tab.bottom() >= tab.Y-s.Y:
		side, room.Y = SideBelow, tab.bottom()
		room.H = s.bottom() - room.Y
	default:
		side, room.H = SideAbove, tab.Y-s.Y
	}
	room.W, room.H = max(room.W, 0), max(room.H, 0)
	return side, room
}

// PanelFrame is where a panel w by h goes beside tab: in PanelRoom, against
// the tab, lined up with the tab's side nearer the screen's middle, and no
// larger than the room.
func PanelFrame(tab Rect, edge string, w, h float64, screens []Screen) Rect {
	side, room := PanelRoom(tab, edge, screens)
	s := room
	if len(screens) > 0 {
		s = screenOf(tab, screens)
	}
	r := Rect{W: min(w, room.W), H: min(h, room.H)}
	switch side {
	case SideLeft, SideRight:
		r.X = room.X
		if side == SideLeft {
			r.X = room.right() - r.W
		}
		r.Y = tab.Y
		if tab.Y+tab.H/2 >= s.Y+s.H/2 {
			r.Y = tab.bottom() - r.H
		}
	default:
		r.Y = room.Y
		if side == SideAbove {
			r.Y = room.bottom() - r.H
		}
		r.X = tab.X
		if tab.X+tab.W/2 >= s.X+s.W/2 {
			r.X = tab.right() - r.W
		}
	}
	r.X = max(min(r.X, room.right()-r.W), room.X)
	r.Y = max(min(r.Y, room.bottom()-r.H), room.Y)
	return r
}

// PanelFree is the corner of the panel PanelFrame places that moves as the
// panel's size changes; the opposite one stays put.
func PanelFree(tab Rect, edge string, w, h float64, screens []Screen) string {
	_, room := PanelRoom(tab, edge, screens)
	w, h = max(min(w, room.W), 1), max(min(h, room.H), 1)
	at, smaller := PanelFrame(tab, edge, w, h, screens), PanelFrame(tab, edge, w-1, h-1, screens)
	vertical, horizontal := "b", "r"
	if smaller.Y > at.Y {
		vertical = "t"
	}
	if smaller.X > at.X {
		horizontal = "l"
	}
	return vertical + horizontal
}

// The frame's size before the page sends its own.
const floatStartW, floatStartH = 112, 32

// defaultPlacement docks the float on the main screen's right edge, a
// quarter down its visible frame.
func defaultPlacement(main Screen) FloatPlacement {
	v := main.Visible
	return FloatPlacement{Edge: EdgeRight, Corner: CornerTopRight, X: v.right(), Y: v.Y + v.H/4, W: floatStartW, H: floatStartH}
}

// Defaults is the app's user defaults, whose domain is the app bundle's
// identifier, brand.LaunchAgent.
type Defaults interface {
	String(key string) string
	SetString(key, value string)
}

// PlacementKey is the defaults key the float's placement is saved under.
var PlacementKey = brand.LaunchAgent() + ".float"

// SavePlacement keeps p in d for the next launch.
func SavePlacement(d Defaults, p FloatPlacement) {
	b, _ := json.Marshal(p)
	d.SetString(PlacementKey, string(b))
}

// LoadPlacement is the placement saved in d, at the start size when it was
// saved without one; false when none is, or it does not read.
func LoadPlacement(d Defaults) (FloatPlacement, bool) {
	var p FloatPlacement
	if json.Unmarshal([]byte(d.String(PlacementKey)), &p) != nil || !p.valid() {
		return FloatPlacement{}, false
	}
	if p.W <= 0 || p.H <= 0 {
		p.W, p.H = floatStartW, floatStartH
	}
	return p, true
}

// FilterKey is the defaults key the float's filter is saved under, beside its
// placement.
var FilterKey = PlacementKey + ".filter"

// SaveFilter keeps f in d for the next launch.
func SaveFilter(d Defaults, f FloatFilter) {
	b, _ := json.Marshal(f)
	d.SetString(FilterKey, string(b))
}

// LoadFilter is the filter saved in d; false when none is, or it does not
// read.
func LoadFilter(d Defaults) (FloatFilter, bool) {
	var f FloatFilter
	if json.Unmarshal([]byte(d.String(FilterKey)), &f) != nil {
		return FloatFilter{}, false
	}
	return f.clean(), true
}

// PanelSizeKey is the defaults key the panel's size is saved under, beside
// the float's placement.
var PanelSizeKey = PlacementKey + ".panel"

// SavePanelSize keeps s in d for the next launch.
func SavePanelSize(d Defaults, s PanelSize) {
	b, _ := json.Marshal(s)
	d.SetString(PanelSizeKey, string(b))
}

// LoadPanelSize is the panel's size saved in d; false when none is, or it
// does not read.
func LoadPanelSize(d Defaults) (PanelSize, bool) {
	var s PanelSize
	if json.Unmarshal([]byte(d.String(PanelSizeKey)), &s) != nil || s.W < 0 || s.H < 0 {
		return PanelSize{}, false
	}
	return s, true
}

// The messages the float's pages send the host, and the modes the panel
// draws in. The tab sends its size (float:size), asks for the panel
// (float:panel, toggling it on a click) and for a peek at an item that
// arrived (float:peek); the panel sends its size and mode (float:size),
// that it closed (float:close), as it does once as it loads, that the person
// pressed one of its resize handles (float:resize), which the host follows,
// and the size they chose, zero sides for the default (float:panelsize). The
// tab also says how its last read of the queue went (float:state: ok, offline
// or failed) whenever it changes. Either opens a route in the main window
// (float:open), hides the widget (float:hide) or sets the filter of the queue
// it shows (float:filter).
const (
	FloatSize      = "float:size"
	FloatOpen      = "float:open"
	FloatHide      = "float:hide"
	FloatOpenPanel = "float:panel"
	FloatPeek      = "float:peek"
	FloatClose     = "float:close"
	FloatState     = "float:state"
	FloatFilterSet = "float:filter"
	FloatResize    = "float:resize"
	FloatPanelSize = "float:panelsize"
	ReadOK         = "ok"
	ReadOffline    = "offline"
	ReadFailed     = "failed"
	ModePanel      = "panel"
	ModePeek       = "peek"
)

// FloatMessage is a message of one of the float's pages, the Window the
// host read it from.
type FloatMessage struct {
	Window string
	Kind   string
	W, H   float64
	Mode   string
	Route  string
	Item   string
	Toggle bool
	Read   string
	Filter FloatFilter
}

// ParseFloatMessage reads raw, a JSON object naming its message in "type";
// false for any other message.
func ParseFloatMessage(raw string) (FloatMessage, bool) {
	var body struct {
		Type   string
		W, H   float64
		Mode   string
		Route  string
		Item   string
		Toggle bool
		Read   string
		Filter *FloatFilter
	}
	if json.Unmarshal([]byte(raw), &body) != nil {
		return FloatMessage{}, false
	}
	m := FloatMessage{Kind: body.Type, W: body.W, H: body.H, Mode: body.Mode, Route: body.Route, Item: body.Item, Toggle: body.Toggle, Read: body.Read}
	if body.Filter != nil {
		m.Filter = *body.Filter
	}
	ok := false
	switch m.Kind {
	case FloatSize:
		ok = m.W > 0 && m.H > 0
	case FloatPeek:
		ok = m.Item != ""
	case FloatPanelSize:
		ok = m.W >= 0 && m.H >= 0
	case FloatOpen, FloatHide, FloatOpenPanel, FloatClose, FloatResize:
		ok = true
	case FloatState:
		ok = m.Read == ReadOK || m.Read == ReadOffline || m.Read == ReadFailed
	case FloatFilterSet:
		ok = body.Filter != nil
	}
	if !ok {
		return FloatMessage{}, false
	}
	return m, true
}

// FloatKeyable says whether the panel may take the keyboard in mode: only
// the full panel does, so a peek never takes it from the app the person
// types in. The tab never does.
func FloatKeyable(mode string) bool { return mode == ModePanel }

// ShowFloat shows the floating widget's tab where the person left it,
// loading its page unless the page loaded at the same URL has reported in.
// When the daemon cannot serve the page yet the float stays wanted, and Run
// shows it once the daemon's events answer.
func (c *Controller) ShowFloat() error {
	c.mu.Lock()
	c.floatWanted = true
	c.mu.Unlock()
	u, err := c.url(FloatTabRoute)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.floatWanted {
		return nil
	}
	reload := u != c.floatURL || !c.pageReady
	if reload {
		c.floatURL, c.pageReady, c.pageRead = u, false, ""
	}
	c.floatShown, c.tellPlace = true, true
	c.unsaid = c.settle()
	c.placeFloat()
	c.cfg.Host.ShowFloat(u, reload)
	return nil
}

// refloat shows the wanted float again as the daemon's events answer: after
// they were lost, or while its page has not reported in, so a page the daemon
// refused or could not serve loads anew. A panel page that never reported in
// loads anew on its next open.
func (c *Controller) refloat(back bool) {
	c.mu.Lock()
	again := c.floatWanted && (back || !c.pageReady)
	if !c.panel.ready {
		c.panel.url, c.panel.pending = "", nil
	}
	c.mu.Unlock()
	if !again {
		return
	}
	if err := c.ShowFloat(); err != nil {
		c.cfg.Log("float: %v", err)
	}
	c.mu.Lock()
	ready := c.unsaid
	c.unsaid = nil
	c.mu.Unlock()
	if ready != nil {
		ready()
	}
}

// HideFloat hides the floating widget, its panel included.
func (c *Controller) HideFloat() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closePanel()
	c.floatWanted, c.floatShown = false, false
	c.unsaid = c.settle()
	c.cfg.Host.HideFloat()
}

// FloatDownAfter is how long the tab's page may say its read of the queue
// failed, or the daemon is offline, and still carry the queue: a read the
// next retry answers posts no banner.
const FloatDownAfter = 10 * time.Second

// FloatSilentAfter is how long after the tab's page last said how its read
// went it stops carrying the queue, as when its script hangs. The page says
// so every FLOAT_STATE_EVERY_MS, well within it.
const FloatSilentAfter = 15 * time.Second

// FloatReady says whether the float shows a tab that carries what waits on
// the user: its page has said how its read of the queue went since it last
// loaded, within FloatSilentAfter, and that read answered, or failed less
// than FloatDownAfter ago.
func (c *Controller) FloatReady() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.carries(time.Now())
}

// carries is FloatReady at now under c.mu.
func (c *Controller) carries(now time.Time) bool {
	if !c.floatShown || c.pageRead == "" || now.Sub(c.stateAt) >= FloatSilentAfter {
		return false
	}
	return c.pageRead == ReadOK || now.Sub(c.downSince) < FloatDownAfter
}

// settle notes whether the float carries the queue now, and arms a check for
// when it would stop unless Run returned; it returns the hook to run, outside
// c.mu, when that changed, else nil. It runs under c.mu.
func (c *Controller) settle() func() {
	now := time.Now()
	carries := c.carries(now)
	if c.recheck != nil {
		c.recheck.Stop()
		c.recheck = nil
	}
	if carries && !c.ended {
		next := c.stateAt.Add(FloatSilentAfter)
		if down := c.downSince.Add(FloatDownAfter); c.pageRead != ReadOK && down.Before(next) {
			next = down
		}
		c.recheck = time.AfterFunc(next.Sub(now), c.recheckFloat)
	}
	if carries == c.carried {
		return nil
	}
	c.carried = carries
	return c.floatReady
}

// recheckFloat settles the float as a check armed by settle comes due.
func (c *Controller) recheckFloat() {
	c.mu.Lock()
	ready := c.settle()
	c.mu.Unlock()
	if ready != nil {
		ready()
	}
}

// OnFloatReady sets what runs when the tab's page or its web content process
// changes whether the float is ready (FloatReady); until set, nothing.
func (c *Controller) OnFloatReady(fn func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.floatReady = fn
}

// OnFloatHide sets what a hide the float's pages ask for does; until set,
// nothing.
func (c *Controller) OnFloatHide(fn func(mode string)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.floatHide = fn
}

// OnFloatHotkey sets what the float's hotkey does; until set, nothing.
func (c *Controller) OnFloatHotkey(fn func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.floatHotkey = fn
}

func (c *Controller) pressFloatHotkey() {
	c.mu.Lock()
	press := c.floatHotkey
	c.mu.Unlock()
	if press != nil {
		press()
	}
}

// placeFloat moves a shown tab to its placement on the known screens, unless
// the person is dragging it, then tells a loaded page where it sits when its
// placement was set anew; it runs under c.mu.
func (c *Controller) placeFloat() {
	if !c.floatShown || len(c.screens) == 0 || c.dragging {
		return
	}
	if !c.placed {
		size := c.placement
		c.placement, c.placed = defaultPlacement(c.screens[0]), true
		if size.W > 0 {
			c.placement.W, c.placement.H = size.W, size.H
		}
	}
	c.tabFrame = ClampToScreens(c.placement, c.screens)
	c.cfg.Host.SetFloatFrame(c.tabFrame)
	if c.tellPlace && c.pageReady {
		c.cfg.Host.PlaceFloat(FloatPlace{Edge: c.placement.Edge, Filter: c.filter})
		c.tellPlace = false
	}
}

func (c *Controller) floatMessage(m FloatMessage) {
	if m.Window == FloatPanel {
		c.panelMessage(m)
		return
	}
	c.mu.Lock()
	c.pageReady = true
	if m.Kind == FloatState {
		if m.Read != ReadOK && (c.pageRead == ReadOK || c.pageRead == "") {
			c.downSince = time.Now()
		}
		c.pageRead, c.stateAt = m.Read, time.Now()
	}
	ready := c.settle()
	c.mu.Unlock()
	if ready != nil {
		ready()
	}
	switch m.Kind {
	case FloatSize:
		c.mu.Lock()
		defer c.mu.Unlock()
		if m.W == c.placement.W && m.H == c.placement.H && !c.tellPlace {
			return
		}
		c.placement.W, c.placement.H = m.W, m.H
		c.placeFloat()
		c.placePanel()
	case FloatOpenPanel:
		c.mu.Lock()
		defer c.mu.Unlock()
		if m.Toggle && c.panel.want == ModePanel {
			c.closePanel()
			return
		}
		c.openPanel(ModePanel, "")
	case FloatPeek:
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.panel.want != ModePanel {
			c.openPanel(ModePeek, m.Item)
		}
	default:
		c.shared(m)
	}
}

// floatGone follows the web content process of the float's window win
// ending: its web view reloads the page, so the tab carries nothing until the
// page reports in again, and the panel is closed until its page does.
func (c *Controller) floatGone(win string) {
	c.mu.Lock()
	if win == FloatPanel {
		c.closePanel()
		c.panel.ready = false
		c.mu.Unlock()
		return
	}
	c.pageReady, c.pageRead = false, ""
	ready := c.settle()
	c.mu.Unlock()
	if ready != nil {
		ready()
	}
}

// shared handles what either page may ask: a route in the main window, a
// hide, or a filter.
func (c *Controller) shared(m FloatMessage) {
	switch m.Kind {
	case FloatOpen:
		_ = c.Show(m.Route)
	case FloatFilterSet:
		c.setFilter(m.Filter)
	case FloatHide:
		c.mu.Lock()
		hide := c.floatHide
		c.mu.Unlock()
		if hide != nil {
			hide(m.Mode)
		}
	}
}

// FloatFilter is the filter of the queue the float shows.
func (c *Controller) FloatFilter() FloatFilter {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.filter
}

// OnFloatFilter sets what runs when the float's filter changes; until set,
// nothing.
func (c *Controller) OnFloatFilter(fn func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.filterSet = fn
}

// setFilter keeps f for the next launch and tells it to both pages, the
// panel's while it shows, when it changed.
func (c *Controller) setFilter(f FloatFilter) {
	f = f.clean()
	c.mu.Lock()
	if f.equal(c.filter) {
		c.mu.Unlock()
		return
	}
	c.filter = f
	if c.cfg.Defaults != nil {
		SaveFilter(c.cfg.Defaults, f)
	}
	c.tellPlace = true
	c.placeFloat()
	if c.panel.want != "" {
		c.tellPlaceOfPanel("")
	}
	heard := c.filterSet
	c.mu.Unlock()
	if heard != nil {
		heard()
	}
}

// floatPanel is the panel window as the controller knows it: the URL its
// page was loaded at, whether that page has reported in since, the mode it
// shows or was asked to show ("" while closed), the request its page has not
// been told yet, the size it last drew at for that mode (0 until it drew)
// and the side, the room and the free corner it was last told.
type floatPanel struct {
	url     string
	ready   bool
	want    string
	pending *PanelPlace
	w, h    float64
	side    string
	room    Rect
	free    string
}

// openPanel asks the panel window to show mode, on item, beside the shown
// tab, loading its page on the first open, or anew at a new address; the page
// is told once it has reported in, and the window shows at the size it then
// sends. It runs under c.mu.
func (c *Controller) openPanel(mode, item string) {
	if !c.floatShown || len(c.screens) == 0 || c.dragging {
		return
	}
	u, err := c.url(FloatPanelRoute)
	if err != nil {
		return
	}
	if u != c.panel.url || !c.panel.ready && c.panel.pending == nil {
		c.panel.url, c.panel.ready = u, false
		c.cfg.Host.LoadFloatPanel(u)
	}
	if mode != c.panel.want {
		c.panel.w, c.panel.h = 0, 0
	}
	c.panel.want = mode
	c.seatPanel()
	c.tellPlaceOfPanel(item)
}

// seatPanel works out the panel's side, room and free corner beside the tab,
// and says whether any changed; it runs under c.mu.
func (c *Controller) seatPanel() bool {
	side, room := PanelRoom(c.tabFrame, c.placement.Edge, c.screens)
	free := PanelFree(c.tabFrame, c.placement.Edge, c.panel.w, c.panel.h, c.screens)
	if side == c.panel.side && room == c.panel.room && free == c.panel.free {
		return false
	}
	c.panel.side, c.panel.room, c.panel.free = side, room, free
	return true
}

// tellPlaceOfPanel tells the panel's page what it was asked to show, on item,
// and the place it has; it runs under c.mu.
func (c *Controller) tellPlaceOfPanel(item string) {
	c.panel.pending = &PanelPlace{
		Mode: c.panel.want, Item: item, Side: c.panel.side, MaxW: c.panel.room.W, MaxH: c.panel.room.H,
		Free: c.panel.free, Size: c.panelSize, Filter: c.filter,
	}
	c.tellPanel()
}

func (c *Controller) tellPanel() {
	if c.panel.ready && c.panel.pending != nil {
		c.cfg.Host.TellFloatPanel(*c.panel.pending)
		c.panel.pending = nil
	}
}

// closePanel hides a panel that was asked to show and tells its page; it
// runs under c.mu.
func (c *Controller) closePanel() {
	if c.panel.want == "" {
		return
	}
	c.panel.want, c.panel.pending, c.panel.w, c.panel.h = "", nil, 0, 0
	c.cfg.Host.HideFloatPanel()
	if c.panel.ready {
		c.cfg.Host.TellFloatPanel(PanelPlace{})
	}
}

// placePanel moves a shown panel beside the tab's frame at the size its page
// last sent, telling the page a place that changed; it runs under c.mu.
func (c *Controller) placePanel() {
	if c.panel.want == "" || c.panel.w == 0 || len(c.screens) == 0 {
		return
	}
	if c.seatPanel() {
		c.tellPlaceOfPanel("")
	}
	c.cfg.Host.ShowFloatPanel(PanelFrame(c.tabFrame, c.placement.Edge, c.panel.w, c.panel.h, c.screens), c.panel.want)
}

// setPanelSize keeps s for the next launch and tells it to the panel's page
// while it shows, so a place told just before it arrived does not undo it.
func (c *Controller) setPanelSize(s PanelSize) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s == c.panelSize {
		return
	}
	c.panelSize = s
	if c.cfg.Defaults != nil {
		SavePanelSize(c.cfg.Defaults, s)
	}
	if c.panel.want != "" {
		c.tellPlaceOfPanel("")
	}
}

// panelMessage follows the panel's page: its first message says it loaded,
// a size shows the window beside the tab in the mode the page draws, and a
// close hides it. The page may turn a peek it drew into the full panel on its
// own, never the full panel into a peek, so a peek's size while the full
// panel was asked, and the full panel's before the page drew the peek asked,
// are late ones, which show nothing.
func (c *Controller) panelMessage(m FloatMessage) {
	c.mu.Lock()
	loaded := !c.panel.ready
	c.panel.ready = true
	switch m.Kind {
	case FloatSize:
		defer c.mu.Unlock()
		if c.panel.want == "" || !c.floatShown || m.Mode != ModePeek && m.Mode != ModePanel || c.panel.want == ModePanel && m.Mode == ModePeek || c.panel.want == ModePeek && m.Mode == ModePanel && c.panel.w == 0 {
			return
		}
		c.panel.want, c.panel.w, c.panel.h = m.Mode, m.W, m.H
		c.placePanel()
		return
	case FloatClose:
		defer c.mu.Unlock()
		if loaded {
			c.tellPanel()
			return
		}
		c.closePanel()
		return
	}
	c.mu.Unlock()
	if m.Kind == FloatPanelSize {
		c.setPanelSize(PanelSize{W: m.W, H: m.H})
		return
	}
	c.shared(m)
}

func (c *Controller) floatMoving() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dragging = true
	c.closePanel()
}

// floatDropped keeps where the person dropped the tab and snaps it there,
// at the size the page last sent.
func (c *Controller) floatDropped(frame Rect) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dragging = false
	if len(c.screens) == 0 {
		return
	}
	p := PlacementOf(frame, c.screens)
	if c.placement.W > 0 {
		p.W, p.H = c.placement.W, c.placement.H
	}
	c.placement, c.placed, c.tellPlace = p, true, true
	if c.cfg.Defaults != nil {
		SavePlacement(c.cfg.Defaults, c.placement)
	}
	c.placeFloat()
}

func (c *Controller) setScreens(screens []Screen) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.screens, c.tellPlace = screens, true
	c.placeFloat()
	c.placePanel()
}

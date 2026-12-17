// Package window decides when and where the cockpit's native window, its
// omnibox panel and the floating widget show; a Host draws them.
package window

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wloophq/wloop/internal/api"
)

// PanelRoute is the cockpit route the panel loads.
const PanelRoute = "panel=omnibox"

// HomeRoute is the cockpit's home. An empty route would keep a shown window where it is.
const HomeRoute = "view=home"

// reconnectAfter is the wait before subscribing again to a daemon that went
// away, the same as the app's wait for the daemon to start.
const reconnectAfter = 200 * time.Millisecond

// Host shows the cockpit natively. Every method returns at once; the host
// runs AppKit work on the main thread.
type Host interface {
	// ShowMain shows, focuses and brings the app forward, in the Dock and
	// ⌘Tab while shown.
	ShowMain(url string)
	// ShowPanel shows the panel without activating the app.
	ShowPanel(url string)
	HidePanel()
	// ShowDetached shows and focuses the secondary window id, opening it at
	// url when none is open; it closes for good and is not restored at
	// relaunch.
	ShowDetached(id, url string)
	// OpenExternal opens url, a web address, in the default browser.
	OpenExternal(url string)
	// ShowFloat shows the floating widget's tab at url on every space,
	// without activating the app or taking the keyboard; reload loads url anew
	// though the tab shows it already.
	ShowFloat(url string, reload bool)
	// HideFloat hides the tab and the panel window.
	HideFloat()
	// SetFloatFrame moves and sizes the floating widget's tab to r.
	SetFloatFrame(r Rect)
	// PlaceFloat tells the tab's page where it sits.
	PlaceFloat(p FloatPlace)
	// LoadFloatPanel loads url in the float's panel window, creating the
	// window, hidden, on the first call.
	LoadFloatPanel(url string)
	// TellFloatPanel tells the panel's page what to show.
	TellFloatPanel(p PanelPlace)
	// ShowFloatPanel moves and sizes the panel window to r and shows it in
	// mode, without taking the keyboard; it may become key only in ModePanel.
	ShowFloatPanel(r Rect, mode string)
	// HideFloatPanel hides the panel window, which hands back the keyboard.
	HideFloatPanel()
	// Listen binds the hotkey, the reopen and opened links; an error leaves
	// the reopen and the links bound.
	Listen(h Handlers) error
}

// Handlers are what a host calls back.
type Handlers struct {
	// Hotkey is an accelerator such as "ctrl+option+space"; "" binds none.
	Hotkey   string
	OnHotkey func()
	// OnReopen runs when the Dock icon is clicked or the bundle is opened
	// again while running.
	OnReopen func()
	// OnPanelHidden runs when the host hid the panel on its own, as on
	// focus loss.
	OnPanelHidden func()
	// OnOpenURL runs for each deep link the system hands the app.
	OnOpenURL func(link string)
	// OnFloat runs for each message the float's pages send, and OnFloatGone
	// when the web content process of the float's window named window
	// (FloatTab or FloatPanel) ends.
	OnFloat     func(m FloatMessage)
	OnFloatGone func(window string)
	// OnFloatMoving runs when the person starts moving the float, and
	// OnFloatDropped with its frame once they let go.
	OnFloatMoving  func()
	OnFloatDropped func(frame Rect)
	// OnScreens runs with the screens, the main screen first, when the host
	// starts listening and whenever they change.
	OnScreens func(screens []Screen)
	// FloatOverFullScreen lets the float show over a full-screen app.
	FloatOverFullScreen bool
	// FloatHotkey is the accelerator that shows and hides the float; ""
	// binds none.
	FloatHotkey   string
	OnFloatHotkey func()
}

// Events is the daemon's events stream.
type Events interface {
	Events(ctx context.Context, client string, since api.Since) (<-chan api.Change, error)
}

// Config is what a Controller needs.
type Config struct {
	Host       Host
	Daemon     Events
	CockpitURL func(route string) (string, error)
	Hotkey     string
	Log        func(format string, args ...any)
	// After is time.After unless a test supplies its own.
	After func(time.Duration) <-chan time.Time
	// Defaults keeps what the person set of the float across launches; nil keeps it
	// for this run only.
	Defaults            Defaults
	FloatOverFullScreen bool
	FloatHotkey         string
	// FloatFilter is the lens query the float's filter starts with until the
	// person sets one, window.float_filter.
	FloatFilter string
}

// Controller keeps one main window, one panel and the floating widget.
type Controller struct {
	cfg        Config
	mu         sync.Mutex
	panelShown bool

	// floatWanted says the float should show, though the daemon could not
	// serve its page yet; floatShown that the host shows it, at floatURL.
	floatWanted, floatShown bool
	floatURL                string
	floatReady              func()
	// placement is where the float goes once placed, its saved placement or
	// the default one on the first screens known.
	placement   FloatPlacement
	placed      bool
	screens     []Screen
	floatHide   func(mode string)
	floatHotkey func()
	// filter narrows the queue the float shows; filterSet runs as it changes.
	filter    FloatFilter
	filterSet func()
	// panelSize is the size the person gave the full panel.
	panelSize PanelSize
	// tabFrame is where the tab was last put; panel is its panel window.
	tabFrame Rect
	panel    floatPanel
	// dragging holds the frame still while the person drags it; tellPlace
	// says the page is due its place, which it gets once it has loaded
	// (pageReady: it sent a message since its last load) and the frame is set.
	dragging, tellPlace, pageReady bool
	// pageRead is how the tab's page last said its read of the queue went, ""
	// until it said, at stateAt; downSince is when it last stopped saying ok.
	pageRead           string
	stateAt, downSince time.Time
	// carried is whether the float carried the queue when last settled;
	// recheck settles it again as that would change with no message.
	carried bool
	recheck *time.Timer
	// unsaid is the hook a ShowFloat or HideFloat the menu bar called under its
	// own lock did not run; refloat runs the one its ShowFloat left.
	unsaid func()
	// ended says Run returned, so no check is armed any more.
	ended bool
}

// New returns a controller of cfg.Host.
func New(cfg Config) *Controller {
	if cfg.Log == nil {
		cfg.Log = func(string, ...any) {}
	}
	if cfg.After == nil {
		cfg.After = time.After
	}
	c := &Controller{cfg: cfg, filter: FloatFilter{Q: cfg.FloatFilter}.clean()}
	if cfg.Defaults != nil {
		c.placement, c.placed = LoadPlacement(cfg.Defaults)
		if f, ok := LoadFilter(cfg.Defaults); ok {
			c.filter = f
		}
		c.panelSize, _ = LoadPanelSize(cfg.Defaults)
	}
	return c
}

// Run binds the host's handlers, then follows the window requests the daemon
// relays until ctx ends, subscribing again whenever the daemon goes away and
// showing the float again once it answers; it returns once the stream it
// follows has closed.
func (c *Controller) Run(ctx context.Context) error {
	err := c.cfg.Host.Listen(Handlers{
		Hotkey:         c.cfg.Hotkey,
		OnHotkey:       c.TogglePanel,
		OnReopen:       func() { _ = c.Show("") },
		OnPanelHidden:  func() { c.setPanel(false) },
		OnOpenURL:      c.OpenLink,
		OnFloat:        c.floatMessage,
		OnFloatGone:    c.floatGone,
		OnFloatMoving:  c.floatMoving,
		OnFloatDropped: c.floatDropped,
		OnScreens:      c.setScreens,

		FloatOverFullScreen: c.cfg.FloatOverFullScreen,
		FloatHotkey:         c.cfg.FloatHotkey,
		OnFloatHotkey:       c.pressFloatHotkey,
	})
	if err != nil {
		c.cfg.Log("window.hotkey %q, window.float_hotkey %q: %v", c.cfg.Hotkey, c.cfg.FloatHotkey, err)
	}
	back := false
	for {
		if changes, err := c.cfg.Daemon.Events(ctx, api.WindowClient, api.Since{}); err == nil {
			c.refloat(back)
			c.follow(ctx, changes)
		}
		back = true
		select {
		case <-ctx.Done():
			c.end()
			return nil
		case <-c.cfg.After(reconnectAfter):
		}
	}
}

// end stops the check settle armed, and arms none again.
func (c *Controller) end() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ended = true
	if c.recheck != nil {
		c.recheck.Stop()
		c.recheck = nil
	}
}

func (c *Controller) follow(ctx context.Context, changes <-chan api.Change) {
	for {
		select {
		case <-ctx.Done():
			for range changes {
			}
			return
		case ch, open := <-changes:
			if !open {
				return
			}
			for _, req := range ch.Windows {
				c.handle(req)
			}
		}
	}
}

func (c *Controller) handle(req api.WindowRequest) {
	switch req.Action {
	case api.WindowOpen:
		_ = c.Show(req.Route)
	case api.WindowPanel:
		c.showPanel()
	case api.WindowHidePanel:
		c.hidePanel()
	case api.WindowDetach:
		c.detach(req.Route)
	case api.WindowExternal:
		c.cfg.Host.OpenExternal(req.URL)
	}
}

// OpenLink shows a deep link's route in the main window; a link it cannot
// read shows the default view, which says so.
func (c *Controller) OpenLink(link string) {
	route, ok := LinkRoute(link)
	if !ok {
		c.cfg.Log("window: %q is not a link the app opens", link)
		route = MalformedLinkRoute
	}
	_ = c.Show(route)
}

// detach shows the item route names in its own window, one per item; a
// route that names none opens in the main window.
func (c *Controller) detach(route string) {
	item := itemOf(route)
	if item == "" {
		_ = c.Show(route)
		return
	}
	u, err := c.url(item + "&" + detailLayout)
	if err != nil {
		return
	}
	c.cfg.Host.ShowDetached(item, u)
}

// Show shows the main window at route ("" keeps where it was) and hides the
// panel; a panel route shows the panel instead, since the panel's page in
// the main window would hand every other route back to it.
func (c *Controller) Show(route string) error {
	if panelRoute(route) {
		c.showPanel()
		return nil
	}
	u, err := c.url(withoutDetailLayout(route))
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg.Host.ShowMain(u)
	c.cfg.Host.HidePanel()
	c.panelShown = false
	return nil
}

// TogglePanel shows the panel, or hides it when it shows.
func (c *Controller) TogglePanel() {
	c.mu.Lock()
	shown := c.panelShown
	c.mu.Unlock()
	if shown {
		c.hidePanel()
		return
	}
	c.showPanel()
}

func (c *Controller) showPanel() {
	u, err := c.url(PanelRoute)
	if err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg.Host.ShowPanel(u)
	c.panelShown = true
}

func (c *Controller) hidePanel() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg.Host.HidePanel()
	c.panelShown = false
}

func (c *Controller) setPanel(shown bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.panelShown = shown
}

func panelRoute(route string) bool {
	q, _ := url.ParseQuery(route)
	return q.Get("panel") != ""
}

// detailLayout is the route flag of a window that shows one item's detail
// alone.
const detailLayout = "layout=detail"

// itemOf is the parameter of route naming the item its detail shows, the
// task before the unit, as the cockpit does; "" when it names none.
func itemOf(route string) string {
	parts := strings.Split(route, "&")
	for _, name := range []string{"task=", "unit="} {
		for _, p := range parts {
			if strings.HasPrefix(p, name) && len(p) > len(name) {
				return p
			}
		}
	}
	return ""
}

func withoutDetailLayout(route string) string {
	parts := strings.Split(route, "&")
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == detailLayout }), "&")
}

func (c *Controller) url(route string) (string, error) {
	u, err := c.cfg.CockpitURL(route)
	if err != nil {
		c.cfg.Log("window: %v", err)
	}
	return u, err
}

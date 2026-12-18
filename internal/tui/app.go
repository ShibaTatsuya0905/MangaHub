package tui

import (
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"mangahub/internal/backend/ws"
	"mangahub/internal/config"
	"mangahub/internal/models"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const (
	pageLogin = "login"
	pageMain  = "main"

	tabCatalog       = "catalog"
	tabLibrary       = "library"
	tabDiscussion    = "discussion"
	tabNotifications = "notifications"
	tabStatus        = "status"

	modalAddLibrary   = "modal_add"
	modalAdminRelease = "modal_release"
)

type App struct {
	app    *tview.Application
	client *Client

	uiStopped atomic.Bool

	rootPages   *tview.Pages
	tabPages    *tview.Pages
	headerBar   *tview.TextView
	statusBar   *tview.TextView
	activeTab   string
	unreadAlert int

	// Login
	loginForm   *tview.Form
	userInput   *tview.InputField
	passInput   *tview.InputField
	loginStatus *tview.TextView

	// Catalog
	searchInput   *tview.InputField
	genreInput    *tview.InputField
	catalogTable  *tview.Table
	detailsView   *tview.TextView
	catalogItems  []models.Manga
	selectedManga *models.Manga
	detailSeq     uint64

	// Library
	libraryTable   *tview.Table
	progressForm   *tview.Form
	chapterInput   *tview.InputField
	statusDropdown *tview.DropDown
	tcpLogView     *tview.TextView
	libraryEntries []models.LibraryEntry
	selectedLibIdx int

	// Discussion (WebSocket)
	roomList       *tview.List
	roomInput      *tview.InputField
	roomUsersView  *tview.TextView
	chatLogView    *tview.TextView
	chatInput      *tview.InputField
	wsToggleBtn    *tview.Button
	currentRoom    string
	wsRooms        []string
	chatTranscript map[string][]string

	// Notifications (UDP)
	udpBanner   *tview.TextView
	udpFeedView *tview.TextView
	udpSubBtn   *tview.Button
	udpEvents   []string

	// Status / Help
	statusDetailsView *tview.TextView
}

func NewApp(cfg config.Config, sessionID string) *App {
	a := &App{
		app:            tview.NewApplication(),
		client:         NewClient(cfg, sessionID),
		activeTab:      tabCatalog,
		selectedLibIdx: -1,
		currentRoom:    "general",
		wsRooms:        append([]string{}, ws.DefaultRooms...),
		chatTranscript: make(map[string][]string),
	}
	a.wireCallbacks()
	a.buildUI()
	a.wireKeys()
	return a
}

func (a *App) Run() error {
	a.app.EnableMouse(true)
	err := a.app.SetRoot(a.rootPages, true).SetFocus(a.loginForm).Run()
	a.uiStopped.Store(true)
	a.client.CloseAll()
	return err
}

func (a *App) quit() {
	a.uiStopped.Store(true)
	a.app.Stop()
}

// queueUpdateDraw đảm bảo mọi cập nhật UI từ goroutine nền đều đi qua event loop của tview
func (a *App) queueUpdateDraw(fn func()) {
	if !a.uiStopped.Load() {
		a.app.QueueUpdateDraw(fn)
	}
}

func (a *App) wireCallbacks() {
	a.client.OnTCPProgress = func(evt models.TCPEvent) {
		a.queueUpdateDraw(func() { a.onTCPProgress(evt) })
	}
	a.client.OnTCPStatus = func(ok bool, detail string) {
		a.queueUpdateDraw(func() {
			a.refreshHeader()
			if a.tcpLogView != nil {
				color := "red"
				if ok {
					color = "green"
				}
				fmt.Fprintf(a.tcpLogView, "[gray]%s[-] [%s][TCP][-] %s\n", time.Now().Format("15:04:05"), color, tview.Escape(detail))
				a.tcpLogView.ScrollToEnd()
			}
			if a.activeTab == tabStatus {
				a.refreshStatusScreen()
			}
		})
	}
	a.client.OnUDPNotification = func(evt models.UDPEvent) {
		a.queueUpdateDraw(func() { a.onUDPAlert(evt) })
	}
	a.client.OnUDPStatus = func(sub bool, localAddr, detail string) {
		a.queueUpdateDraw(func() {
			a.refreshHeader()
			a.refreshUDPBanner(sub, localAddr, detail)
			if a.activeTab == tabStatus {
				a.refreshStatusScreen()
			}
		})
	}
	a.client.OnWSMessage = func(msg models.WSMessage) {
		a.queueUpdateDraw(func() { a.onWSMessage(msg) })
	}
	a.client.OnWSStatus = func(ok bool, room, _ string) {
		a.queueUpdateDraw(func() {
			if room != "" {
				a.currentRoom = room
			}
			a.refreshHeader()
			if a.wsToggleBtn != nil {
				if ok {
					a.wsToggleBtn.SetLabel("Disconnect WS")
				} else {
					a.wsToggleBtn.SetLabel("Connect WS")
				}
			}
			if a.activeTab == tabStatus {
				a.refreshStatusScreen()
			}
		})
	}
}

func (a *App) buildUI() {
	a.rootPages = tview.NewPages()
	a.rootPages.AddPage(pageLogin, a.buildLoginScreen(), true, true)
	a.rootPages.AddPage(pageMain, a.buildMainScreen(), true, false)
}

func (a *App) buildLoginScreen() tview.Primitive {
	banner := tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignCenter).
		SetText("[yellow::b]MANGAHUB TUI[-:-:-]\n[aqua]HTTP REST | TCP Sync | UDP Notify | WebSocket Chat | gRPC Catalog[-]")

	a.loginStatus = tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignCenter).
		SetText("[gray]Enter username & password to Login or Register[-]")

	a.userInput = tview.NewInputField().SetLabel("Username").SetFieldWidth(28)
	a.passInput = tview.NewInputField().SetLabel("Password").SetFieldWidth(28).SetMaskCharacter('*')

	a.loginForm = tview.NewForm()
	a.loginForm.SetBorder(true).SetTitle(" Login / Register ")
	a.loginForm.AddFormItem(a.userInput)
	a.loginForm.AddFormItem(a.passInput)
	a.loginForm.AddButton("Login", func() { a.submitAuth(false) })
	a.loginForm.AddButton("Register", func() { a.submitAuth(true) })
	a.loginForm.AddButton("Quit", func() { a.quit() })
	a.loginForm.SetButtonsAlign(tview.AlignCenter)

	card := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(banner, 3, 0, false).
		AddItem(a.loginForm, 11, 0, true).
		AddItem(a.loginStatus, 2, 0, false)

	return centerModal(card, 70, 17)
}

func (a *App) buildMainScreen() tview.Primitive {
	a.headerBar = tview.NewTextView().SetDynamicColors(true).SetWrap(false)
	a.headerBar.SetBackgroundColor(tcell.ColorDarkSlateGray)

	a.statusBar = tview.NewTextView().SetDynamicColors(true).SetWrap(false)
	a.statusBar.SetBackgroundColor(tcell.ColorBlack)

	a.tabPages = tview.NewPages()
	a.tabPages.AddPage(tabCatalog, a.buildCatalogTab(), true, true)
	a.tabPages.AddPage(tabLibrary, a.buildLibraryTab(), true, false)
	a.tabPages.AddPage(tabDiscussion, a.buildDiscussionTab(), true, false)
	a.tabPages.AddPage(tabNotifications, a.buildNotificationsTab(), true, false)
	a.tabPages.AddPage(tabStatus, a.buildStatusTab(), true, false)

	a.refreshHeader()
	a.setStatus("[green]Ready.[-] Press F1-F5 to switch tabs | Ctrl+Q to quit")

	return tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.headerBar, 2, 0, false).
		AddItem(a.tabPages, 0, 1, true).
		AddItem(a.statusBar, 1, 0, false)
}

func (a *App) buildCatalogTab() tview.Primitive {
	a.searchInput = tview.NewInputField().SetLabel(" Search: ").SetFieldWidth(25).SetPlaceholder("title or author...")
	a.genreInput = tview.NewInputField().SetLabel(" Genre: ").SetFieldWidth(15).SetPlaceholder("Shounen...")

	searchBtn := tview.NewButton("Search").SetSelectedFunc(func() {
		a.loadCatalog(a.searchInput.GetText(), a.genreInput.GetText())
	})
	resetBtn := tview.NewButton("Reset").SetSelectedFunc(func() {
		a.searchInput.SetText("")
		a.genreInput.SetText("")
		a.loadCatalog("", "")
	})

	a.searchInput.SetDoneFunc(func(k tcell.Key) {
		if k == tcell.KeyEnter {
			a.loadCatalog(a.searchInput.GetText(), a.genreInput.GetText())
			a.app.SetFocus(a.catalogTable)
		} else if k == tcell.KeyTab {
			a.app.SetFocus(a.genreInput)
		}
	})
	a.genreInput.SetDoneFunc(func(k tcell.Key) {
		if k == tcell.KeyEnter {
			a.loadCatalog(a.searchInput.GetText(), a.genreInput.GetText())
			a.app.SetFocus(a.catalogTable)
		} else if k == tcell.KeyTab {
			a.app.SetFocus(a.catalogTable)
		}
	})

	searchBar := tview.NewFlex().
		AddItem(a.searchInput, 36, 0, false).
		AddItem(a.genreInput, 25, 0, false).
		AddItem(searchBtn, 10, 0, false).
		AddItem(tview.NewBox(), 1, 0, false).
		AddItem(resetBtn, 9, 0, false).
		AddItem(tview.NewBox(), 0, 1, false)
	searchBar.SetBorder(true).SetTitle(" Manga Search (HTTP -> gRPC) ")

	a.catalogTable = tview.NewTable().SetSelectable(true, false).SetFixed(1, 0)
	a.catalogTable.SetBorder(true).SetTitle(" Catalog (/ search, a add to library) ")
	a.catalogTable.SetSelectionChangedFunc(func(row, _ int) {
		if row >= 1 && row-1 < len(a.catalogItems) {
			a.fetchMangaDetails(a.catalogItems[row-1].ID)
		}
	})
	a.catalogTable.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		switch ev.Rune() {
		case '/':
			a.app.SetFocus(a.searchInput)
			return nil
		case 'a', 'A':
			a.openAddLibraryModal()
			return nil
		}
		if ev.Key() == tcell.KeyTab {
			a.app.SetFocus(a.searchInput)
			return nil
		}
		return ev
	})

	a.detailsView = tview.NewTextView().SetDynamicColors(true).SetWordWrap(true).SetScrollable(true)
	a.detailsView.SetBorder(true).SetTitle(" Manga Details ")

	addBtn := tview.NewButton("Add to Library [a]").SetSelectedFunc(func() { a.openAddLibraryModal() })
	chatBtn := tview.NewButton("Discuss Room").SetSelectedFunc(func() {
		if a.selectedManga == nil {
			return
		}
		targetRoom := a.selectedManga.ID
		// Nếu chưa kết nối WS thì đặt sẵn currentRoom trước để switchTab nối thẳng vào phòng này
		if ok, _ := a.client.WSStatus(); ok {
			a.switchTab(tabDiscussion)
			a.joinChatRoom(targetRoom)
		} else {
			a.ensureRoom(targetRoom)
			a.currentRoom = targetRoom
			a.rebuildRoomList()
			a.switchTab(tabDiscussion)
		}
	})

	actions := tview.NewFlex().
		AddItem(addBtn, 20, 0, false).
		AddItem(tview.NewBox(), 1, 0, false).
		AddItem(chatBtn, 16, 0, false).
		AddItem(tview.NewBox(), 0, 1, false)

	right := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.detailsView, 0, 1, false).
		AddItem(actions, 1, 0, false)

	body := tview.NewFlex().
		AddItem(a.catalogTable, 0, 3, true).
		AddItem(right, 0, 2, false)

	return tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(searchBar, 3, 0, false).
		AddItem(body, 0, 1, true)
}

func (a *App) buildLibraryTab() tview.Primitive {
	a.libraryTable = tview.NewTable().SetSelectable(true, false).SetFixed(1, 0)
	a.libraryTable.SetBorder(true).SetTitle(" My Library (Tab -> edit progress, r -> reload) ")
	a.libraryTable.SetSelectionChangedFunc(func(row, _ int) {
		if row >= 1 && row-1 < len(a.libraryEntries) {
			a.selectedLibIdx = row - 1
			a.populateProgressForm(a.libraryEntries[a.selectedLibIdx])
		}
	})
	a.libraryTable.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyTab {
			a.app.SetFocus(a.progressForm)
			return nil
		}
		if ev.Rune() == 'r' || ev.Rune() == 'R' {
			a.loadLibrary()
			return nil
		}
		return ev
	})

	a.chapterInput = tview.NewInputField().SetLabel("Current Chapter").SetFieldWidth(10)
	a.statusDropdown = tview.NewDropDown().SetLabel("Status").
		SetOptions([]string{models.StatusPlanToRead, models.StatusReading, models.StatusCompleted}, nil)

	a.progressForm = tview.NewForm()
	a.progressForm.SetBorder(true).SetTitle(" Update Progress (HTTP PUT -> TCP Sync) ")
	a.progressForm.AddFormItem(a.chapterInput)
	a.progressForm.AddFormItem(a.statusDropdown)
	a.progressForm.AddButton("Save", func() { a.saveProgress() })
	a.progressForm.AddButton("Reload", func() { a.loadLibrary() })
	a.progressForm.AddButton("Remove", func() { a.removeLibraryEntry() })
	a.progressForm.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyEscape {
			a.app.SetFocus(a.libraryTable)
			return nil
		}
		return ev
	})

	a.tcpLogView = tview.NewTextView().SetDynamicColors(true).SetWordWrap(true).SetScrollable(true).
		SetText("[gray]Waiting for TCP progress_updated events from other sessions...[-]\n")
	a.tcpLogView.SetBorder(true).SetTitle(" TCP Live Sync Log ")

	right := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.progressForm, 10, 0, false).
		AddItem(a.tcpLogView, 0, 1, false)

	return tview.NewFlex().
		AddItem(a.libraryTable, 0, 3, true).
		AddItem(right, 0, 2, false)
}

func (a *App) buildDiscussionTab() tview.Primitive {
	a.roomList = tview.NewList().ShowSecondaryText(false)
	a.roomList.SetBorder(true).SetTitle(" Rooms ")
	a.rebuildRoomList()

	a.roomInput = tview.NewInputField().SetLabel("Join #: ").SetFieldWidth(14).SetPlaceholder("room-name")
	a.roomInput.SetDoneFunc(func(k tcell.Key) {
		if k == tcell.KeyEnter {
			room := strings.TrimSpace(a.roomInput.GetText())
			a.roomInput.SetText("")
			if room != "" {
				a.joinChatRoom(room)
				a.app.SetFocus(a.chatInput)
			}
		} else if k == tcell.KeyTab {
			a.app.SetFocus(a.chatInput)
		}
	})

	a.roomUsersView = tview.NewTextView().SetDynamicColors(true).SetScrollable(true)
	a.roomUsersView.SetBorder(true).SetTitle(" Online in Room ")

	a.wsToggleBtn = tview.NewButton("Disconnect WS").SetSelectedFunc(func() {
		if ok, room := a.client.WSStatus(); ok {
			go a.client.DisconnectWS()
		} else {
			a.connectWSAsync(room)
		}
	})

	left := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.roomList, 0, 2, false).
		AddItem(a.roomInput, 1, 0, false).
		AddItem(a.roomUsersView, 0, 1, false).
		AddItem(a.wsToggleBtn, 1, 0, false)

	a.chatLogView = tview.NewTextView().SetDynamicColors(true).SetWordWrap(true).SetScrollable(true)
	a.chatLogView.SetBorder(true).SetTitle(" Live Discussion (#general) ")

	a.chatInput = tview.NewInputField().SetLabel(" Message: ").SetPlaceholder("Type message + Enter (Tab -> rooms)")
	a.chatInput.SetDoneFunc(func(k tcell.Key) {
		if k == tcell.KeyEnter {
			txt := strings.TrimSpace(a.chatInput.GetText())
			a.chatInput.SetText("")
			if txt != "" {
				go func() {
					if err := a.client.SendChat(txt); err != nil {
						a.queueUpdateDraw(func() { a.setStatus("[red]Chat error:[-] " + tview.Escape(err.Error())) })
					}
				}()
			}
		} else if k == tcell.KeyTab || k == tcell.KeyEscape {
			a.app.SetFocus(a.roomList)
		}
	})

	a.roomList.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyTab {
			a.app.SetFocus(a.roomInput)
			return nil
		}
		return ev
	})

	right := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.chatLogView, 0, 1, false).
		AddItem(a.chatInput, 1, 0, true)

	return tview.NewFlex().
		AddItem(left, 26, 0, false).
		AddItem(right, 0, 1, true)
}

func (a *App) buildNotificationsTab() tview.Primitive {
	a.udpBanner = tview.NewTextView().SetDynamicColors(true)
	a.udpBanner.SetBorder(true).SetTitle(" UDP Alert Subscription (Best-Effort) ")
	a.refreshUDPBanner(false, "", "Not subscribed yet")

	a.udpSubBtn = tview.NewButton("Subscribe UDP").SetSelectedFunc(func() {
		go func() {
			err := a.client.SubscribeUDP()
			a.queueUpdateDraw(func() {
				if err != nil {
					a.setStatus("[red]UDP subscribe failed:[-] " + tview.Escape(err.Error()))
				} else {
					a.setStatus("[green]Subscribed to UDP alerts[-]")
				}
			})
		}()
	})
	unsubBtn := tview.NewButton("Unsubscribe UDP").SetSelectedFunc(func() {
		go a.client.UnsubscribeUDP()
	})
	releaseBtn := tview.NewButton("Demo: Release Chapter").SetSelectedFunc(func() {
		a.openAdminReleaseModal()
	})

	controls := tview.NewFlex().
		AddItem(a.udpSubBtn, 18, 0, true).
		AddItem(tview.NewBox(), 1, 0, false).
		AddItem(unsubBtn, 19, 0, false).
		AddItem(tview.NewBox(), 1, 0, false).
		AddItem(releaseBtn, 25, 0, false).
		AddItem(tview.NewBox(), 0, 1, false)

	a.udpFeedView = tview.NewTextView().SetDynamicColors(true).SetWordWrap(true).SetScrollable(true).
		SetText("[gray]Subscribe UDP above, then trigger Demo: Release Chapter to observe datagram alerts.[-]\n")
	a.udpFeedView.SetBorder(true).SetTitle(" Incoming UDP Alerts ")

	return tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.udpBanner, 4, 0, false).
		AddItem(controls, 1, 0, true).
		AddItem(a.udpFeedView, 0, 1, false)
}

func (a *App) buildStatusTab() tview.Primitive {
	a.statusDetailsView = tview.NewTextView().SetDynamicColors(true).SetWordWrap(true).SetScrollable(true)
	a.statusDetailsView.SetBorder(true).SetTitle(" Connection Status & /api/health ")

	helpView := tview.NewTextView().SetDynamicColors(true).SetWordWrap(true).SetText(
		"[yellow::b]Shortcuts[-:-:-]\n" +
			"  F1: Catalog   F2: My Library   F3: Discussion\n" +
			"  F4: Alerts    F5: Status/Help  Tab: Switch focus\n" +
			"  /: Search     a: Add library   r: Reload\n" +
			"  Ctrl+Q: Quit\n",
	)
	helpView.SetBorder(true).SetTitle(" Help ")

	refreshBtn := tview.NewButton("Refresh Health").SetSelectedFunc(func() { a.refreshStatusScreen() })
	reconTCPBtn := tview.NewButton("Reconnect TCP").SetSelectedFunc(func() {
		go func() {
			err := a.client.ConnectTCP()
			a.queueUpdateDraw(func() {
				if err != nil {
					a.setStatus("[red]TCP reconnect error:[-] " + tview.Escape(err.Error()))
				}
				a.refreshStatusScreen()
			})
		}()
	})
	logoutBtn := tview.NewButton("Logout").SetSelectedFunc(func() { a.logout() })
	quitBtn := tview.NewButton("Quit").SetSelectedFunc(func() { a.quit() })

	btns := tview.NewFlex().
		AddItem(refreshBtn, 18, 0, true).
		AddItem(tview.NewBox(), 1, 0, false).
		AddItem(reconTCPBtn, 17, 0, false).
		AddItem(tview.NewBox(), 1, 0, false).
		AddItem(logoutBtn, 10, 0, false).
		AddItem(tview.NewBox(), 1, 0, false).
		AddItem(quitBtn, 8, 0, false).
		AddItem(tview.NewBox(), 0, 1, false)

	left := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.statusDetailsView, 0, 1, false).
		AddItem(btns, 1, 0, true)

	return tview.NewFlex().
		AddItem(left, 0, 1, true).
		AddItem(helpView, 0, 1, false)
}

func (a *App) wireKeys() {
	a.app.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyCtrlQ {
			a.quit()
			return nil
		}
		front, _ := a.rootPages.GetFrontPage()
		if front == modalAddLibrary || front == modalAdminRelease {
			if ev.Key() == tcell.KeyEscape {
				a.rootPages.RemovePage(front)
				a.focusActiveTab()
				return nil
			}
			return ev
		}
		if front != pageMain {
			return ev
		}
		switch ev.Key() {
		case tcell.KeyF1:
			a.switchTab(tabCatalog)
			return nil
		case tcell.KeyF2:
			a.switchTab(tabLibrary)
			return nil
		case tcell.KeyF3:
			a.switchTab(tabDiscussion)
			return nil
		case tcell.KeyF4:
			a.switchTab(tabNotifications)
			return nil
		case tcell.KeyF5:
			a.switchTab(tabStatus)
			return nil
		}
		return ev
	})
}

func (a *App) switchTab(tab string) {
	a.activeTab = tab
	if tab == tabNotifications {
		a.unreadAlert = 0
	}
	a.tabPages.SwitchToPage(tab)
	a.refreshHeader()
	a.focusActiveTab()

	switch tab {
	case tabCatalog:
		if len(a.catalogItems) == 0 {
			a.loadCatalog(a.searchInput.GetText(), a.genreInput.GetText())
		}
	case tabLibrary:
		a.loadLibrary()
	case tabDiscussion:
		if ok, _ := a.client.WSStatus(); !ok {
			a.connectWSAsync(a.currentRoom)
		}
	case tabStatus:
		a.refreshStatusScreen()
	}
}

func (a *App) focusActiveTab() {
	switch a.activeTab {
	case tabCatalog:
		a.app.SetFocus(a.catalogTable)
	case tabLibrary:
		a.app.SetFocus(a.libraryTable)
	case tabDiscussion:
		a.app.SetFocus(a.chatInput)
	case tabNotifications:
		a.app.SetFocus(a.udpSubBtn)
	case tabStatus:
		a.app.SetFocus(a.statusDetailsView)
	}
}

func (a *App) refreshHeader() {
	if a.headerBar == nil {
		return
	}
	tcpBadge := "[red]TCP:OFF[-]"
	if a.client.IsTCPConnected() {
		tcpBadge = "[green]TCP:ON[-]"
	}
	udpSub, _ := a.client.UDPStatus()
	udpBadge := "[gray]UDP:OFF[-]"
	if udpSub {
		udpBadge = "[green]UDP:SUB[-]"
	}
	wsOK, wsRoom := a.client.WSStatus()
	wsBadge := "[gray]WS:OFF[-]"
	if wsOK {
		wsBadge = fmt.Sprintf("[green]WS:#%s[-]", tview.Escape(wsRoom))
	}
	tab := func(id, label string) string {
		if a.activeTab == id {
			return "[black:yellow:b] " + label + " [-:-:-]"
		}
		return "[white] " + label + " [-]"
	}
	alertLbl := "F4:Alerts"
	if a.unreadAlert > 0 {
		alertLbl = fmt.Sprintf("F4:Alerts(%d)", a.unreadAlert)
	}
	l1 := fmt.Sprintf(" [yellow::b]MangaHub[-]  User:[aqua]%s[-]  Session:[gray]%s[-]   %s  %s  %s",
		tview.Escape(a.client.User().Username), tview.Escape(a.client.SessionID()), tcpBadge, udpBadge, wsBadge)
	l2 := " " + strings.Join([]string{
		tab(tabCatalog, "F1:Catalog"),
		tab(tabLibrary, "F2:My Library"),
		tab(tabDiscussion, "F3:Discussion"),
		tab(tabNotifications, alertLbl),
		tab(tabStatus, "F5:Status/Help"),
	}, " ")
	a.headerBar.SetText(l1 + "\n" + l2)
}

func (a *App) setStatus(msg string) {
	if a.statusBar != nil {
		a.statusBar.SetText(" " + msg)
	}
}

// ---------------- Logic Handlers ----------------

func (a *App) submitAuth(isRegister bool) {
	u := strings.TrimSpace(a.userInput.GetText())
	p := a.passInput.GetText()
	if u == "" || p == "" {
		a.loginStatus.SetText("[red]Username and password are required[-]")
		return
	}
	a.loginStatus.SetText("[yellow]Authenticating...[-]")
	go func() {
		var (
			resp models.AuthResponse
			err  error
		)
		if isRegister {
			resp, err = a.client.Register(u, p)
		} else {
			resp, err = a.client.Login(u, p)
		}
		a.queueUpdateDraw(func() {
			if err != nil {
				a.loginStatus.SetText("[red]" + tview.Escape(err.Error()) + "[-]")
				return
			}
			a.client.SetSession(resp.Token, resp.User)
			a.rootPages.SwitchToPage(pageMain)
			a.switchTab(tabCatalog)
			a.setStatus("[green]Logged in as " + tview.Escape(resp.User.Username) + "[-]")
			go func() { _ = a.client.ConnectTCP() }()
			a.loadLibrary()
		})
	}()
}

func (a *App) logout() {
	go func() {
		a.client.CloseAll()
		a.queueUpdateDraw(func() {
			a.client.SetSession("", models.User{})
			a.catalogItems = nil
			a.libraryEntries = nil
			a.selectedManga = nil
			a.selectedLibIdx = -1
			a.udpEvents = nil
			a.chatTranscript = make(map[string][]string)
			a.userInput.SetText("")
			a.passInput.SetText("")
			a.loginStatus.SetText("[green]Logged out[-]")
			a.rootPages.SwitchToPage(pageLogin)
			a.app.SetFocus(a.loginForm)
		})
	}()
}

func (a *App) loadCatalog(query, genre string) {
	a.setStatus("[yellow]Searching via HTTP -> gRPC...[-]")
	go func() {
		items, err := a.client.SearchManga(query, genre, "")
		a.queueUpdateDraw(func() {
			if err != nil {
				a.catalogItems = nil
				a.renderCatalogTable()
				a.detailsView.SetText("[red]Catalog unavailable:[-]\n\n" + tview.Escape(err.Error()))
				a.setStatus("[red]" + tview.Escape(err.Error()) + "[-]")
				return
			}
			a.catalogItems = items
			a.renderCatalogTable()
			if len(items) == 0 {
				a.selectedManga = nil
				a.detailsView.SetText("[yellow]No results found.[-]")
				a.setStatus("[yellow]0 results[-]")
				return
			}
			a.catalogTable.Select(1, 0)
			a.fetchMangaDetails(items[0].ID)
			a.setStatus(fmt.Sprintf("[green]Found %d manga[-]", len(items)))
		})
	}()
}

func (a *App) renderCatalogTable() {
	a.catalogTable.Clear()
	headers := []string{"ID", "Title", "Author", "Status", "Chapters"}
	for col, h := range headers {
		a.catalogTable.SetCell(0, col, tview.NewTableCell(h).SetTextColor(tcell.ColorYellow).SetSelectable(false))
	}
	for i, m := range a.catalogItems {
		r := i + 1
		a.catalogTable.SetCell(r, 0, tview.NewTableCell(m.ID).SetTextColor(tcell.ColorAqua))
		a.catalogTable.SetCell(r, 1, tview.NewTableCell(m.Title).SetExpansion(2))
		a.catalogTable.SetCell(r, 2, tview.NewTableCell(m.Author).SetExpansion(1))
		a.catalogTable.SetCell(r, 3, tview.NewTableCell(m.Status))
		a.catalogTable.SetCell(r, 4, tview.NewTableCell(strconv.Itoa(m.TotalChapters)).SetAlign(tview.AlignRight))
	}
}

func (a *App) fetchMangaDetails(id string) {
	a.detailSeq++
	seq := a.detailSeq
	go func() {
		m, dur, err := a.client.GetManga(id)
		a.queueUpdateDraw(func() {
			if seq != a.detailSeq {
				return
			}
			if err != nil {
				a.detailsView.SetText("[red]Details failed:[-]\n" + tview.Escape(err.Error()))
				return
			}
			a.selectedManga = &m
			a.detailsView.SetText(fmt.Sprintf(
				"[yellow::b]%s[-:-:-]\nID: [aqua]%s[-]\nAuthor: %s\nGenres: %s\nStatus: %s\nTotal Chapters: [green::b]%d[-:-:-]\n(gRPC %dms)\n\n%s",
				tview.Escape(m.Title), tview.Escape(m.ID), tview.Escape(m.Author),
				tview.Escape(strings.Join(m.Genres, ", ")), tview.Escape(m.Status),
				m.TotalChapters, dur.Milliseconds(), tview.Escape(m.Description),
			))
		})
	}()
}

func (a *App) openAddLibraryModal() {
	if a.selectedManga == nil {
		return
	}
	m := *a.selectedManga
	status := models.StatusReading
	chStr := "0"

	form := tview.NewForm()
	form.SetBorder(true).SetTitle(fmt.Sprintf(" Add '%s' (0..%d) ", m.Title, m.TotalChapters))
	form.AddDropDown("Status", []string{models.StatusPlanToRead, models.StatusReading, models.StatusCompleted}, 1, func(opt string, _ int) {
		status = opt
	})
	form.AddInputField("Chapter", "0", 8, nil, func(t string) { chStr = t })
	form.AddButton("Add", func() {
		ch, err := strconv.Atoi(strings.TrimSpace(chStr))
		if err != nil {
			a.setStatus("[red]Invalid chapter number[-]")
			return
		}
		a.rootPages.RemovePage(modalAddLibrary)
		a.focusActiveTab()
		go func() {
			entry, err := a.client.AddToLibrary(m.ID, status, ch)
			a.queueUpdateDraw(func() {
				if err != nil {
					a.setStatus("[red]" + tview.Escape(err.Error()) + "[-]")
					return
				}
				a.setStatus("[green]Added " + tview.Escape(entry.MangaID) + " to library[-]")
				a.loadLibrary()
			})
		}()
	})
	form.AddButton("Cancel", func() {
		a.rootPages.RemovePage(modalAddLibrary)
		a.focusActiveTab()
	})
	a.rootPages.AddPage(modalAddLibrary, centerModal(form, 56, 11), true, true)
	a.app.SetFocus(form)
}

func (a *App) loadLibrary() {
	go func() {
		entries, err := a.client.ListLibrary()
		a.queueUpdateDraw(func() {
			if err != nil {
				a.setStatus("[red]Load library failed:[-] " + tview.Escape(err.Error()))
				return
			}
			a.libraryEntries = entries
			a.renderLibraryTable()
			if len(entries) > 0 {
				if a.selectedLibIdx < 0 || a.selectedLibIdx >= len(entries) {
					a.selectedLibIdx = 0
				}
				a.libraryTable.Select(a.selectedLibIdx+1, 0)
				a.populateProgressForm(entries[a.selectedLibIdx])
			} else {
				a.selectedLibIdx = -1
			}
		})
	}()
}

func (a *App) renderLibraryTable() {
	a.libraryTable.Clear()
	for col, h := range []string{"Manga ID", "Title", "Status", "Progress", "Ver"} {
		a.libraryTable.SetCell(0, col, tview.NewTableCell(h).SetTextColor(tcell.ColorYellow).SetSelectable(false))
	}
	for i, e := range a.libraryEntries {
		r := i + 1
		title := e.Title
		if title == "" {
			title = e.MangaID
		}
		prog := fmt.Sprintf("%d", e.CurrentChapter)
		if e.TotalChapters > 0 {
			prog = fmt.Sprintf("%d / %d", e.CurrentChapter, e.TotalChapters)
		}
		a.libraryTable.SetCell(r, 0, tview.NewTableCell(e.MangaID).SetTextColor(tcell.ColorAqua))
		a.libraryTable.SetCell(r, 1, tview.NewTableCell(title).SetExpansion(2))
		a.libraryTable.SetCell(r, 2, tview.NewTableCell(e.Status))
		a.libraryTable.SetCell(r, 3, tview.NewTableCell(prog).SetTextColor(tcell.ColorGreen))
		a.libraryTable.SetCell(r, 4, tview.NewTableCell(fmt.Sprintf("v%d", e.Version)).SetTextColor(tcell.ColorYellow))
	}
}

func (a *App) populateProgressForm(e models.LibraryEntry) {
	a.progressForm.SetTitle(fmt.Sprintf(" Update: %s (0..%d) ", e.MangaID, e.TotalChapters))
	a.chapterInput.SetText(strconv.Itoa(e.CurrentChapter))
	switch e.Status {
	case models.StatusPlanToRead:
		a.statusDropdown.SetCurrentOption(0)
	case models.StatusReading:
		a.statusDropdown.SetCurrentOption(1)
	case models.StatusCompleted:
		a.statusDropdown.SetCurrentOption(2)
	}
}

func (a *App) saveProgress() {
	if a.selectedLibIdx < 0 || a.selectedLibIdx >= len(a.libraryEntries) {
		return
	}
	mangaID := a.libraryEntries[a.selectedLibIdx].MangaID
	ch, err := strconv.Atoi(strings.TrimSpace(a.chapterInput.GetText()))
	if err != nil {
		a.setStatus("[red]Chapter must be an integer[-]")
		return
	}
	_, st := a.statusDropdown.GetCurrentOption()

	go func() {
		entry, peers, err := a.client.UpdateProgress(mangaID, ch, st)
		a.queueUpdateDraw(func() {
			if err != nil {
				a.setStatus("[red]" + tview.Escape(err.Error()) + "[-]")
				return
			}
			for i := range a.libraryEntries {
				if a.libraryEntries[i].MangaID == entry.MangaID {
					a.libraryEntries[i] = entry
					break
				}
			}
			a.renderLibraryTable()
			a.populateProgressForm(entry)
			a.setStatus(fmt.Sprintf("[green]Saved %s ch.%d (v%d) -> pushed TCP to %d peer(s)[-]", entry.MangaID, entry.CurrentChapter, entry.Version, peers))
			a.app.SetFocus(a.libraryTable)
		})
	}()
}

func (a *App) removeLibraryEntry() {
	if a.selectedLibIdx < 0 || a.selectedLibIdx >= len(a.libraryEntries) {
		return
	}
	mangaID := a.libraryEntries[a.selectedLibIdx].MangaID
	go func() {
		err := a.client.RemoveFromLibrary(mangaID)
		a.queueUpdateDraw(func() {
			if err != nil {
				a.setStatus("[red]" + tview.Escape(err.Error()) + "[-]")
				return
			}
			a.loadLibrary()
		})
	}()
}

func (a *App) onTCPProgress(evt models.TCPEvent) {
	for i := range a.libraryEntries {
		if a.libraryEntries[i].MangaID == evt.MangaID {
			a.libraryEntries[i].CurrentChapter = evt.Chapter
			if evt.Status != "" {
				a.libraryEntries[i].Status = evt.Status
			}
			if evt.Version > 0 {
				a.libraryEntries[i].Version = evt.Version
			}
			if a.selectedLibIdx == i {
				a.populateProgressForm(a.libraryEntries[i])
			}
			break
		}
	}
	a.renderLibraryTable()
	fmt.Fprintf(a.tcpLogView, "[gray]%s[-] [green][SYNC][-] %s -> Ch.%d (v%d)\n",
		time.Now().Format("15:04:05"), tview.Escape(evt.MangaID), evt.Chapter, evt.Version)
	a.tcpLogView.ScrollToEnd()
	a.setStatus(fmt.Sprintf("[black:green:b] TCP SYNC [-:-:-] [green]%s -> Ch.%d (v%d)[-]", evt.MangaID, evt.Chapter, evt.Version))
}

// ---------------- WebSocket Helpers ----------------

func (a *App) rebuildRoomList() {
	a.roomList.Clear()
	for _, r := range a.wsRooms {
		room := r
		prefix := "  #"
		if room == a.currentRoom {
			prefix = "> #"
		}
		a.roomList.AddItem(prefix+room, "", 0, func() {
			a.joinChatRoom(room)
			a.app.SetFocus(a.chatInput)
		})
	}
}

func (a *App) ensureRoom(room string) {
	for _, r := range a.wsRooms {
		if r == room {
			return
		}
	}
	a.wsRooms = append(a.wsRooms, room)
}

func (a *App) connectWSAsync(room string) {
	go func() {
		if err := a.client.ConnectWS(room); err != nil {
			a.queueUpdateDraw(func() { a.setStatus("[red]WS connect failed:[-] " + tview.Escape(err.Error())) })
		}
	}()
}

func (a *App) joinChatRoom(room string) {
	sanitized, ok := ws.SanitizeRoom(room)
	if !ok {
		a.setStatus("[red]Invalid room name (use letters, numbers, _ or -)[-]")
		return
	}
	a.ensureRoom(sanitized)
	a.currentRoom = sanitized
	a.chatLogView.SetTitle(" Live Discussion (#" + sanitized + ") ")
	a.rebuildRoomList()
	a.renderChat(sanitized)
	go func() {
		if err := a.client.JoinRoom(sanitized); err != nil {
			a.queueUpdateDraw(func() { a.setStatus("[red]" + tview.Escape(err.Error()) + "[-]") })
		}
	}()
}

func (a *App) onWSMessage(msg models.WSMessage) {
	stamp := time.Now().Format("15:04:05")
	switch msg.Type {
	case "joined":
		a.currentRoom = msg.Room
		a.ensureRoom(msg.Room)
		a.chatLogView.SetTitle(" Live Discussion (#" + msg.Room + ") ")
		a.rebuildRoomList()
		a.renderUsers(msg.Users)
	case "system":
		a.chatTranscript[msg.Room] = append(a.chatTranscript[msg.Room], fmt.Sprintf("[gray]%s[-] [yellow]* %s[-]", stamp, tview.Escape(msg.Text)))
		if msg.Room == a.currentRoom {
			a.renderChat(msg.Room)
			a.renderUsers(msg.Users)
		}
	case "chat":
		line := fmt.Sprintf("[gray]%s[-] [aqua::b]%s[-:-:-]: %s", stamp, tview.Escape(msg.Username), tview.Escape(msg.Text))
		a.chatTranscript[msg.Room] = append(a.chatTranscript[msg.Room], line)
		if msg.Room == a.currentRoom {
			a.renderChat(msg.Room)
		}
	case "error":
		a.setStatus("[red]WS error:[-] " + tview.Escape(msg.Error))
	}
}

func (a *App) renderChat(room string) {
	a.chatLogView.SetText(strings.Join(a.chatTranscript[room], "\n") + "\n")
	a.chatLogView.ScrollToEnd()
}

func (a *App) renderUsers(users []string) {
	var sb strings.Builder
	for _, u := range users {
		sb.WriteString("[green]●[-] " + tview.Escape(u) + "\n")
	}
	a.roomUsersView.SetText(sb.String())
}

// ---------------- UDP Helpers ----------------

func (a *App) refreshUDPBanner(sub bool, localAddr, detail string) {
	if a.udpBanner == nil {
		return
	}
	if sub {
		a.udpBanner.SetText(fmt.Sprintf("[green::b]SUBSCRIBED[-:-:-]  Local:%s  Server:%s\n[gray]%s[-]",
			tview.Escape(localAddr), tview.Escape(a.client.Config().UDPAddr), tview.Escape(detail)))
	} else {
		a.udpBanner.SetText(fmt.Sprintf("[yellow::b]NOT SUBSCRIBED[-:-:-]  Server:%s\n[gray]%s[-]",
			tview.Escape(a.client.Config().UDPAddr), tview.Escape(detail)))
	}
}

func (a *App) onUDPAlert(evt models.UDPEvent) {
	line := fmt.Sprintf("[gray]%s[-] [black:yellow:b] NEW CHAPTER [-:-:-] [aqua]%s[-] Ch.[green::b]%d[-:-:-] (%s)",
		time.Now().Format("15:04:05"), tview.Escape(evt.MangaID), evt.Chapter, tview.Escape(evt.Message))
	a.udpEvents = append(a.udpEvents, line)
	a.udpFeedView.SetText(strings.Join(a.udpEvents, "\n") + "\n")
	a.udpFeedView.ScrollToEnd()

	if a.activeTab != tabNotifications {
		a.unreadAlert++
		a.refreshHeader()
	}
	for i := range a.libraryEntries {
		if a.libraryEntries[i].MangaID == evt.MangaID && evt.Chapter > a.libraryEntries[i].TotalChapters {
			a.libraryEntries[i].TotalChapters = evt.Chapter
		}
	}
	a.renderLibraryTable()
	for i := range a.catalogItems {
		if a.catalogItems[i].ID == evt.MangaID && evt.Chapter > a.catalogItems[i].TotalChapters {
			a.catalogItems[i].TotalChapters = evt.Chapter
		}
	}
	a.renderCatalogTable()
	if a.selectedManga != nil && a.selectedManga.ID == evt.MangaID {
		a.fetchMangaDetails(evt.MangaID)
	}
	a.setStatus(fmt.Sprintf("[black:yellow:b] UDP ALERT [-:-:-] [yellow]%s Ch.%d released![-]", tview.Escape(evt.MangaID), evt.Chapter))
}

func (a *App) openAdminReleaseModal() {
	mangaID := "one-piece"
	if a.selectedManga != nil {
		mangaID = a.selectedManga.ID
	}
	chStr := ""
	adminTok := a.client.Config().AdminToken

	form := tview.NewForm()
	form.SetBorder(true).SetTitle(" Demo Admin Chapter Release (gRPC -> UDP) ")
	form.AddInputField("Manga ID", mangaID, 25, nil, func(t string) { mangaID = t })
	form.AddInputField("New Total (blank=+1)", "", 10, nil, func(t string) { chStr = t })
	form.AddPasswordField("Admin Token", adminTok, 25, '*', func(t string) { adminTok = t })
	form.AddButton("Release", func() {
		ch := 0
		if strings.TrimSpace(chStr) != "" {
			n, err := strconv.Atoi(strings.TrimSpace(chStr))
			if err != nil || n <= 0 {
				a.setStatus("[red]Chapter must be positive integer[-]")
				return
			}
			ch = n
		}
		a.rootPages.RemovePage(modalAdminRelease)
		a.focusActiveTab()
		go func() {
			m, hits, err := a.client.TriggerAdminRelease(strings.TrimSpace(mangaID), ch, adminTok)
			a.queueUpdateDraw(func() {
				if err != nil {
					a.setStatus("[red]Release failed:[-] " + tview.Escape(err.Error()))
					return
				}
				a.setStatus(fmt.Sprintf("[green]Released %s Ch.%d (UDP hits=%d)[-]", m.ID, m.TotalChapters, hits))
			})
		}()
	})
	form.AddButton("Cancel", func() {
		a.rootPages.RemovePage(modalAdminRelease)
		a.focusActiveTab()
	})
	a.rootPages.AddPage(modalAdminRelease, centerModal(form, 64, 13), true, true)
	a.app.SetFocus(form)
}

func (a *App) refreshStatusScreen() {
	go func() {
		h, err := a.client.Health()
		a.queueUpdateDraw(func() {
			if err != nil {
				a.statusDetailsView.SetText("[red]Backend unreachable:[-] " + tview.Escape(err.Error()))
				return
			}
			a.statusDetailsView.SetText(fmt.Sprintf(
				"[yellow::b]Client[-:-:-]\n  User: %s\n  Session: %s\n  TCP Connected: %v\n\n"+
					"[yellow::b]Backend /api/health[-:-:-]\n  Status: %s\n  SQLite: %s\n  Catalog gRPC: %s\n"+
					"  TCP Conns: %d\n  UDP Subs: %d\n  WS Clients: %d\n",
				tview.Escape(a.client.User().Username), tview.Escape(a.client.SessionID()), a.client.IsTCPConnected(),
				h.Status, h.Database, h.CatalogGRPC, h.TCPConnections, h.UDPSubscribers, h.WebSocketClients,
			))
		})
	}()
}

func centerModal(p tview.Primitive, w, h int) tview.Primitive {
	return tview.NewFlex().
		AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().SetDirection(tview.FlexRow).
			AddItem(nil, 0, 1, false).
			AddItem(p, h, 1, true).
			AddItem(nil, 0, 1, false), w, 1, true).
		AddItem(nil, 0, 1, false)
}

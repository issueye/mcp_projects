package browser

import (
	"sync"
	"time"
)

// revealPoll 是窗口恢复显示后,等 WebView2 真正能出图的轮询上限与间隔。
//
// 固定 sleep 不可靠:Windows 的 wmShowWindow 是异步消息,ShowInactive 返回时
// controller 的 put_IsVisible(true) 可能还没落地,250ms 只是经验值,机器慢或
// 页面重时会不够。改为轮询 CapturePage —— 它就是后面真正要用的那条路,
// 它成功即代表可以截图。
const (
	revealPollTimeout  = 3 * time.Second
	revealPollInterval = 50 * time.Millisecond
)

// revealOps 是 revealForCapture 需要的窗口操作。抽出来是为了让引用计数逻辑
// 能在没有真实窗口的测试里跑。
type revealOps struct {
	visible func() bool
	focused func() bool
	show    func() // 显示但不抢焦点
	hide    func()
	// ready 探测页面是否已能出图;nil 表示没有可探测的 web view。
	ready func() error
}

// revealForCapture 让一个隐藏的窗口在截图期间临时显示,返回的函数把它藏回去。
//
// 根因在 mygo 的 Windows 后端:wmShowWindow 时宿主窗口被标记为 hidden
// (internal/windows/window.go),随后 placeEmbedded 对每个 WebView2 controller
// 调 put_IsVisible(false)(internal/windows/webview_embed.go),页面因此不绘制,
// CapturePreview 拿不到像素。stdio MCP 用 --hidden 拉起应用后窗口一直是隐藏的,
// 截图必须先让窗口可见。
//
// target 是即将截图的 tab:只有它的 web view 需要确认能出图。mygo 只给当前
// 布局里的 web view 置 shown(placeWebViews 会把其余的置 false),所以探测别的
// tab 没有意义。target 为 nil 时退化为不探测,只显示窗口。
//
// 三条边界:
//
//   - 窗口本来就可见(用户自己在用)时什么都不做,返回空函数——截图不该动用户的窗口。
//   - 用 ShowInactive 而不是 Show:Windows 上是 SW_SHOWNOACTIVATE,不抢键盘焦点,
//     不会打断用户正在输入的东西。
//   - 并发截图共享同一次显示:引用计数归零才隐藏,期间不反复显隐。
//
// 锁在窗口操作期间持有:Screenshot 只从控制服务的 HTTP handler goroutine 进来,
// 主线程不会碰 m.reveal,所以不会与 onMain 互等。
func (m *Manager) revealForCapture(target *Tab) func() {
	if m.win == nil {
		return func() {}
	}
	ops := revealOps{
		visible: m.win.IsVisible,
		focused: m.win.IsFocused,
		show:    m.win.ShowInactive,
		hide:    m.win.Hide,
	}
	if target != nil && target.View != nil {
		view := target.View
		ops.ready = func() error {
			_, err := view.CapturePage()
			return err
		}
	}
	return m.reveal.acquire(ops, revealPollTimeout, revealPollInterval)
}

// acquire 显示一个隐藏的窗口并返回恢复函数;窗口本来就可见时不动它。
func (s *revealState) acquire(ops revealOps, timeout, interval time.Duration) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refs == 0 {
		s.restore = !ops.visible()
		if s.restore {
			ops.show()
			// 轮询到页面真能出图为止,而不是固定 sleep:后面真正要用的就是
			// CapturePage 这条路,它成功即代表可以截图。探测失败不算错误 ——
			// 真正的截图会给出准确报错,这里只是别抢跑。
			if ops.ready != nil && timeout > 0 && interval > 0 {
				deadline := time.Now().Add(timeout)
				for {
					if err := ops.ready(); err == nil {
						break
					}
					if !time.Now().Before(deadline) {
						break
					}
					time.Sleep(interval)
				}
			}
		}
	}
	s.refs++
	// 幂等:重复调用不能让引用计数变负,否则后一个截图会提前把窗口藏掉。
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.refs--
			if s.refs > 0 || !s.restore {
				return
			}
			s.restore = false
			// 窗口在截图期间拿到了键盘焦点,说明有人主动显示了它(托盘的「显示窗口」
			// 是 Show + Focus,而我们的 ShowInactive 不抢焦点)。这种窗口不属于我们,
			// 藏回去会打断正在看它的人。
			if ops.focused() {
				return
			}
			ops.hide()
		})
	}
}

// revealState coordinates revealForCapture.
type revealState struct {
	mu      sync.Mutex
	refs    int
	restore bool
}

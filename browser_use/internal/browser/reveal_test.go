package browser

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeWindow 记录 reveal 对窗口做了什么,让引用计数逻辑不必真窗口就能测。
type fakeWindow struct {
	mu      sync.Mutex
	visible bool
	focused bool

	shows atomic.Int32
	hides atomic.Int32

	// readyFail 剩余多少次探测要失败;0 表示探测立即成功。
	readyFail int
	// readyCalls 记录探测被调了几次。
	readyCalls atomic.Int32
}

func (f *fakeWindow) ops() revealOps {
	return revealOps{
		visible: func() bool {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.visible
		},
		focused: func() bool {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.focused
		},
		show: func() {
			f.shows.Add(1)
			f.mu.Lock()
			f.visible = true
			f.mu.Unlock()
		},
		hide: func() {
			f.hides.Add(1)
			f.mu.Lock()
			f.visible = false
			f.mu.Unlock()
		},
		ready: f.ready,
	}
}

// ready 模拟 CapturePage:先失败 readyFail 次再成功。
func (f *fakeWindow) ready() error {
	f.readyCalls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.readyFail > 0 {
		f.readyFail--
		return errors.New("page has not painted yet")
	}
	return nil
}

// acquireNoPoll 是测试用的 acquire:不轮询(避免真等),只测引用计数与显隐。
func (s *revealState) acquireNoPoll(ops revealOps) func() {
	return s.acquire(ops, 0, 0)
}

// TestRevealShowsHiddenWindowAndHidesItBack 钉住主路径:隐藏的窗口在截图期间
// 显示一次,结束后藏回去。
func TestRevealShowsHiddenWindowAndHidesItBack(t *testing.T) {
	w := &fakeWindow{visible: false}
	var s revealState

	restore := s.acquireNoPoll(w.ops())
	if got := w.shows.Load(); got != 1 {
		t.Fatalf("显示次数 = %d, 期望 1", got)
	}
	if !w.visible {
		t.Fatal("截图期间窗口应当可见")
	}
	restore()
	if got := w.hides.Load(); got != 1 {
		t.Fatalf("隐藏次数 = %d, 期望 1", got)
	}
	if w.visible {
		t.Fatal("截图结束后窗口应当恢复隐藏")
	}
}

// TestRevealLeavesVisibleWindowAlone 钉住「不动用户的窗口」:窗口本来就可见时
// 既不显示也不隐藏——截图不该把用户正在看的窗口藏掉。也不该白探测一轮。
func TestRevealLeavesVisibleWindowAlone(t *testing.T) {
	w := &fakeWindow{visible: true}
	var s revealState

	restore := s.acquireNoPoll(w.ops())
	restore()

	if got := w.shows.Load(); got != 0 {
		t.Fatalf("显示次数 = %d, 期望 0(窗口本来就可见)", got)
	}
	if got := w.hides.Load(); got != 0 {
		t.Fatalf("隐藏次数 = %d, 期望 0(不该藏用户的窗口)", got)
	}
	if got := w.readyCalls.Load(); got != 0 {
		t.Fatalf("探测次数 = %d, 期望 0(窗口本来就可见,不必探测)", got)
	}
	if !w.visible {
		t.Fatal("用户可见的窗口必须保持可见")
	}
}

// TestRevealKeepsWindowWhenUserFocusedIt 钉住「截图期间用户主动显示了窗口」:
// 托盘的「显示窗口」是 Show + Focus,这种窗口不属于 reveal,藏回去会打断正在
// 看它的人。
func TestRevealKeepsWindowWhenUserFocusedIt(t *testing.T) {
	w := &fakeWindow{visible: false}
	var s revealState

	restore := s.acquireNoPoll(w.ops())
	// 截图期间用户点了托盘的「显示窗口」。
	w.mu.Lock()
	w.focused = true
	w.mu.Unlock()

	restore()
	if got := w.hides.Load(); got != 0 {
		t.Fatalf("隐藏次数 = %d, 期望 0(用户已接管窗口)", got)
	}
	if !w.visible {
		t.Fatal("用户接管的窗口必须保持可见")
	}
}

// TestRevealPollsUntilPagePaints 钉住轮询的核心价值:页面没画出来时继续等,
// 画出来就立刻返回——比固定 sleep 快,也更稳。
func TestRevealPollsUntilPagePaints(t *testing.T) {
	w := &fakeWindow{visible: false, readyFail: 3}
	var s revealState

	start := time.Now()
	restore := s.acquire(w.ops(), 2*time.Second, 10*time.Millisecond)
	elapsed := time.Since(start)

	if got := w.readyCalls.Load(); got != 4 {
		t.Fatalf("探测次数 = %d, 期望 4(3 次失败 + 1 次成功)", got)
	}
	if !w.visible {
		t.Fatal("截图期间窗口应当可见")
	}
	// 4 次探测、间隔 10ms:应远小于 2s 的上限。
	if elapsed > time.Second {
		t.Fatalf("轮询耗时 %v, 期望远小于上限(成功即返回)", elapsed)
	}
	restore()
	if got := w.hides.Load(); got != 1 {
		t.Fatalf("隐藏次数 = %d, 期望 1", got)
	}
}

// TestRevealPollGivesUpAtTimeout 钉住上限:页面一直画不出来时不能无限等,
// 到点就放行——真正的截图会给出准确报错,reveal 不该抢跑也不该卡死。
func TestRevealPollGivesUpAtTimeout(t *testing.T) {
	w := &fakeWindow{visible: false, readyFail: 1 << 30} // 永远失败
	var s revealState

	const timeout = 120 * time.Millisecond
	start := time.Now()
	restore := s.acquire(w.ops(), timeout, 10*time.Millisecond)
	elapsed := time.Since(start)

	if elapsed < timeout {
		t.Fatalf("轮询耗时 %v, 期望不早于上限 %v", elapsed, timeout)
	}
	if elapsed > timeout+time.Second {
		t.Fatalf("轮询耗时 %v, 期望接近上限 %v(不该无限等)", elapsed, timeout)
	}
	if !w.visible {
		t.Fatal("超时后窗口仍应保持可见,交给真正的截图去报错")
	}
	restore()
	if got := w.hides.Load(); got != 1 {
		t.Fatalf("隐藏次数 = %d, 期望 1", got)
	}
}

// TestRevealSkipsPollWithoutTarget 钉住无探测目标时的退化:target 为 nil
// (没有 web view)时只显示窗口,不轮询、不阻塞。
func TestRevealSkipsPollWithoutTarget(t *testing.T) {
	w := &fakeWindow{visible: false}
	ops := w.ops()
	ops.ready = nil
	var s revealState

	start := time.Now()
	restore := s.acquire(ops, 2*time.Second, 10*time.Millisecond)
	elapsed := time.Since(start)

	if got := w.readyCalls.Load(); got != 0 {
		t.Fatalf("探测次数 = %d, 期望 0(无探测目标)", got)
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("无探测目标时耗时 %v, 期望立即返回", elapsed)
	}
	if got := w.shows.Load(); got != 1 {
		t.Fatalf("显示次数 = %d, 期望 1", got)
	}
	restore()
}

// TestRevealConcurrentCapturesShareOneShow 钉住并发语义:多个截图共享同一次
// 显示,只在最后一个结束时隐藏,期间不反复显隐(否则窗口会闪)。
func TestRevealConcurrentCapturesShareOneShow(t *testing.T) {
	w := &fakeWindow{visible: false}
	var s revealState

	const n = 8
	var wg sync.WaitGroup
	ready := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			restore := s.acquireNoPoll(w.ops())
			<-ready // 都进来之后再一起结束
			restore()
		}()
	}
	// 等所有截图都拿到引用:此时窗口必须仍可见,且只显示过一次。
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.mu.Lock()
		refs := s.refs
		s.mu.Unlock()
		if refs == n {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("引用计数 = %d, 期望 %d", refs, n)
		}
		time.Sleep(time.Millisecond)
	}
	if got := w.shows.Load(); got != 1 {
		t.Fatalf("显示次数 = %d, 期望 1(并发共享一次)", got)
	}
	if !w.visible {
		t.Fatal("还有截图在跑,窗口必须保持可见")
	}

	close(ready)
	wg.Wait()

	if got := w.hides.Load(); got != 1 {
		t.Fatalf("隐藏次数 = %d, 期望 1", got)
	}
	if w.visible {
		t.Fatal("全部结束后窗口应当恢复隐藏")
	}
}

// TestRevealRestoreIsIdempotent 钉住幂等:重复调用恢复函数不能让引用计数变负,
// 否则后一个截图会提前把窗口藏掉。
func TestRevealRestoreIsIdempotent(t *testing.T) {
	w := &fakeWindow{visible: false}
	var s revealState

	first := s.acquireNoPoll(w.ops())
	second := s.acquireNoPoll(w.ops())

	first()
	first() // 重复调用必须无害
	first()

	s.mu.Lock()
	refs := s.refs
	s.mu.Unlock()
	if refs != 1 {
		t.Fatalf("引用计数 = %d, 期望 1(第二个截图仍持有)", refs)
	}
	if !w.visible {
		t.Fatal("还有截图在跑,窗口必须保持可见")
	}

	second()
	s.mu.Lock()
	refs = s.refs
	s.mu.Unlock()
	if refs != 0 {
		t.Fatalf("引用计数 = %d, 期望 0", refs)
	}
	if got := w.hides.Load(); got != 1 {
		t.Fatalf("隐藏次数 = %d, 期望 1", got)
	}
}

// TestRevealStateIsReusableAcrossCaptures 钉住可复用:一轮截图结束后状态归零,
// 下一轮仍然正常工作(不残留上一次的 restore 标志)。
func TestRevealStateIsReusableAcrossCaptures(t *testing.T) {
	w := &fakeWindow{visible: false}
	var s revealState

	for i := 0; i < 3; i++ {
		restore := s.acquireNoPoll(w.ops())
		restore()
		if got := w.shows.Load(); got != int32(i+1) {
			t.Fatalf("第 %d 轮显示次数 = %d, 期望 %d", i+1, got, i+1)
		}
		if got := w.hides.Load(); got != int32(i+1) {
			t.Fatalf("第 %d 轮隐藏次数 = %d, 期望 %d", i+1, got, i+1)
		}
	}
}

// TestRevealNilWindowIsNoop 钉住无窗口时的空操作:测试里的 Manager 没有窗口,
// revealForCapture 不能 panic。
func TestRevealNilWindowIsNoop(t *testing.T) {
	m := &Manager{}
	restore := m.revealForCapture(nil)
	if restore == nil {
		t.Fatal("恢复函数不能为 nil")
	}
	restore() // 不 panic 即通过
}

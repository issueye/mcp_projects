package store

// 本文件覆盖「往 mcp.json 合并一条」的无损性，以及备份命名与只读绑定。
// 合并写的是用户的真实配置文件（MCP 客户端真正加载的那份），丢了字段比报错更糟。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"blackbear/internal/model"
	"blackbear/internal/scan"
)

// mergeFixture 在库目录下建一个 mcp.json 作为合并目标。
func mergeFixture(t *testing.T, initial string) (*Store, string) {
	t.Helper()
	st := newGroupStore(t)
	path := filepath.Join(st.Dir(), "merge-target", "mcp.json")
	writeFile(t, path, initial)
	return st, path
}

// topLevelKeys 按出现顺序返回顶层对象的键。
func topLevelKeys(t *testing.T, raw []byte) []string {
	t.Helper()
	obj, err := decodeOrdered(raw)
	if err != nil {
		t.Fatalf("解析顶层对象: %v\n%s", err, raw)
	}
	keys := make([]string, 0, len(obj))
	for _, f := range obj {
		keys = append(keys, f.Key)
	}
	return keys
}

// serversField 取出 servers 字段的原始 JSON。
func serversField(t *testing.T, raw []byte) []byte {
	t.Helper()
	obj, err := decodeOrdered(raw)
	if err != nil {
		t.Fatalf("解析顶层对象: %v\n%s", err, raw)
	}
	for _, f := range obj {
		if strings.EqualFold(f.Key, "servers") {
			return f.Value
		}
	}
	t.Fatalf("结果里没有 servers 字段:\n%s", raw)
	return nil
}

// mapEntries 把 map 形态的 servers 解成保持顺序的条目列表。
func mapEntries(t *testing.T, servers []byte) orderedObject {
	t.Helper()
	obj, err := decodeOrdered(servers)
	if err != nil {
		t.Fatalf("servers 不是对象: %v\n%s", err, servers)
	}
	return obj
}

// arrayEntries 把数组形态的 servers 解成条目列表。
func arrayEntries(t *testing.T, servers []byte) []json.RawMessage {
	t.Helper()
	var arr []json.RawMessage
	if err := json.Unmarshal(servers, &arr); err != nil {
		t.Fatalf("servers 不是数组: %v\n%s", err, servers)
	}
	return arr
}

func asMap(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("解析条目: %v\n%s", err, raw)
	}
	return m
}

func TestMergePreservesUnknownFieldsAndMapShape(t *testing.T) {
	st, path := mergeFixture(t, `{
  "$schema": "https://example.com/mcp.schema.json",
  "servers": {
    "keep-me": {"type": "stdio", "command": "k", "headers": {"X-Trace": "1"}, "autoApprove": ["a", "b"]},
    "Night-Mem": {"command": "old", "args": ["a"], "disabled": true}
  },
  "version": 1
}`)

	updated, err := st.MergeMCPServerToFile(model.MCPServer{
		ID: "night-mem", Transport: model.TransportStdio, Command: "new", Args: []string{"b"},
	}, path)
	if err != nil {
		t.Fatalf("MergeMCPServerToFile: %v", err)
	}
	if !updated {
		t.Fatal("同 id（不分大小写）应报告覆盖")
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读结果: %v", err)
	}

	// 顶层键的顺序与内容原样保留，本工具不认识的键也不能丢。
	if keys := topLevelKeys(t, raw); strings.Join(keys, ",") != "$schema,servers,version" {
		t.Fatalf("顶层键顺序被打乱: %v\n%s", keys, raw)
	}
	if obj, _ := decodeOrdered(raw); string(obj[0].Value) != `"https://example.com/mcp.schema.json"` {
		t.Fatalf("顶层未知字段的值变了: %s", obj[0].Value)
	}

	// servers 仍是 map 形态，键的顺序与大小写不变。
	entries := mapEntries(t, serversField(t, raw))
	if len(entries) != 2 || entries[0].Key != "keep-me" || entries[1].Key != "Night-Mem" {
		t.Fatalf("servers 形态或键顺序变了: %+v\n%s", entries, raw)
	}

	// 没动的条目：本工具不认识的字段一个都不能少。这是回归的重点 ——
	// 旧实现把整份配置解析成结构体再写回去，headers / type / autoApprove 会全丢。
	keep := asMap(t, entries[0].Value)
	for field, want := range map[string]any{
		"type":        "stdio",
		"command":     "k",
		"headers":     map[string]any{"X-Trace": "1"},
		"autoApprove": []any{"a", "b"},
	} {
		if !reflect.DeepEqual(keep[field], want) {
			t.Errorf("未改动的条目 %q 字段丢了或变了: got %#v, want %#v", field, keep[field], want)
		}
	}

	// 被覆盖的那条按新配置整体替换（表单承诺的是"覆盖该条"），不残留旧字段。
	replaced := asMap(t, entries[1].Value)
	if replaced["command"] != "new" || replaced["id"] != "night-mem" {
		t.Fatalf("覆盖后的条目不对: %v", replaced)
	}
	if _, has := replaced["disabled"]; has {
		t.Fatalf("同 id 条目应被整体替换，不该残留旧字段 disabled: %v", replaced)
	}

	// 库里没有的 id 追加到末尾，其余条目不动。
	if updated, err := st.MergeMCPServerToFile(model.MCPServer{
		ID: "brand-new", Transport: model.TransportStream, URL: "http://127.0.0.1:9/mcp",
	}, path); err != nil || updated {
		t.Fatalf("追加新条目: updated=%v err=%v", updated, err)
	}
	raw, _ = os.ReadFile(path)
	if entries = mapEntries(t, serversField(t, raw)); len(entries) != 3 || entries[2].Key != "brand-new" {
		t.Fatalf("新条目应追加到末尾: %+v\n%s", entries, raw)
	}
}

func TestMergePreservesArrayShape(t *testing.T) {
	st, path := mergeFixture(t, `[{"id":"keep-me","transport":"http","url":"http://k/mcp","headers":{"Authorization":"Bearer x"}},{"id":"old","transport":"stdio","command":"c"}]`)

	updated, err := st.MergeMCPServerToFile(model.MCPServer{
		ID: "old", Transport: model.TransportStdio, Command: "new",
	}, path)
	if err != nil || !updated {
		t.Fatalf("覆盖: updated=%v err=%v", updated, err)
	}
	if _, err := st.MergeMCPServerToFile(model.MCPServer{
		ID: "third", Transport: model.TransportStdio, Command: "t",
	}, path); err != nil {
		t.Fatalf("追加: %v", err)
	}

	raw, _ := os.ReadFile(path)
	if !strings.HasPrefix(strings.TrimSpace(string(raw)), "[") {
		t.Fatalf("顶层仍是数组才对，形态被改写了:\n%s", raw)
	}
	items := arrayEntries(t, raw)
	if len(items) != 3 {
		t.Fatalf("应有 3 条，实际 %d:\n%s", len(items), raw)
	}
	if keep := asMap(t, items[0]); keep["headers"] == nil || keep["url"] != "http://k/mcp" {
		t.Fatalf("未改动条目的未知字段丢了: %v", keep)
	}
	if got := asMap(t, items[1]); got["command"] != "new" {
		t.Fatalf("覆盖后的条目不对: %v", got)
	}
	if got := asMap(t, items[2]); got["id"] != "third" {
		t.Fatalf("新条目应在末尾: %v", got)
	}

	// 写出去的文件必须还是扫描器能读的，否则等于留下一份谁都读不了的配置。
	servers, issues, err := scan.ParseMCPFile(path)
	if err != nil {
		t.Fatalf("合并后的文件扫描器读不了: %v\n%s", err, raw)
	}
	if len(servers) != 3 || len(issues) != 0 {
		t.Fatalf("合并后应能扫出 3 条且无 issue，实际 %d 条 / %d issue", len(servers), len(issues))
	}
}

func TestMergeIntoFileWithoutServers(t *testing.T) {
	st, path := mergeFixture(t, `{"version": 1, "other": {"x": [1, 2]}}`)

	updated, err := st.MergeMCPServerToFile(model.MCPServer{
		ID: "solo", Transport: model.TransportStdio, Command: "c",
	}, path)
	if err != nil || updated {
		t.Fatalf("updated=%v err=%v", updated, err)
	}

	raw, _ := os.ReadFile(path)
	if keys := topLevelKeys(t, raw); strings.Join(keys, ",") != "version,other,servers" {
		t.Fatalf("应在原字段之后追加 servers，实际键序 %v\n%s", keys, raw)
	}
	items := arrayEntries(t, serversField(t, raw))
	if len(items) != 1 || asMap(t, items[0])["id"] != "solo" {
		t.Fatalf("servers 内容不对: %s", serversField(t, raw))
	}
	obj, _ := decodeOrdered(raw)
	// RawMessage 会带上缩进空白，所以按语义比而不是按字节比。
	if other := asMap(t, obj[1].Value); !reflect.DeepEqual(other, map[string]any{"x": []any{1.0, 2.0}}) {
		t.Fatalf("其它顶层字段应原样保留，实际 %v", other)
	}
}

func TestMergeCreatesCanonicalFileWhenMissing(t *testing.T) {
	st := newGroupStore(t)
	path := filepath.Join(st.Dir(), "nowhere", "mcp.json")

	updated, err := st.MergeMCPServerToFile(model.MCPServer{
		ID: "solo", Transport: model.TransportStdio, Command: "c", Env: map[string]string{"T": "v"},
	}, path)
	if err != nil || updated {
		t.Fatalf("目标不存在时按新建处理: updated=%v err=%v", updated, err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读结果: %v", err)
	}
	var out mcpFile
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("新建文件不是规范的 mcp.json: %v\n%s", err, raw)
	}
	if out.Version != Version || len(out.Servers) != 1 || out.Servers[0].Command != "c" {
		t.Fatalf("新建文件内容不对: %s", raw)
	}
	// 目标本来就不存在，没有东西可备份。
	if backups, _ := st.Backups(); len(backups) != 0 {
		t.Fatalf("不应产生备份，实际 %v", backups)
	}
}

// TestMergeRejectsBrokenFile 目标文件坏掉时必须报错并且一个字节都不动，
// 不能拿一份残缺的配置去覆盖它。
func TestMergeRejectsBrokenFile(t *testing.T) {
	cases := map[string]string{
		"JSON 语法坏":         `{"servers": [ {"id":"a"`,
		"servers 类型不对":     `{"servers": "nope"}`,
		"servers 数组里混了非对象": `{"servers": [{"id":"a"}, 42]}`,
	}
	for name, initial := range cases {
		st, path := mergeFixture(t, initial)
		if _, err := st.MergeMCPServerToFile(model.MCPServer{
			ID: "x", Transport: model.TransportStdio, Command: "c",
		}, path); err == nil {
			t.Errorf("%s：应报错", name)
		}
		raw, _ := os.ReadFile(path)
		if string(raw) != initial {
			t.Errorf("%s：失败后文件被改动了:\n%s", name, raw)
		}
		if backups, _ := st.Backups(); len(backups) != 0 {
			t.Errorf("%s：失败前不应产生备份，实际 %d 个", name, len(backups))
		}
	}
}

// TestBackupSameSecondDoesNotOverwrite 同一秒内连写两次，两份备份都要留着。
// 备份名精确到秒，撞名时若直接覆盖，第一次写之前的内容就找不回来了。
func TestBackupSameSecondDoesNotOverwrite(t *testing.T) {
	st := newGroupStore(t)
	path := filepath.Join(st.Dir(), "notes.json")

	writeFile(t, path, "v1")
	if err := st.backupExisting(path); err != nil {
		t.Fatalf("第一次备份: %v", err)
	}
	writeFile(t, path, "v2")
	if err := st.backupExisting(path); err != nil {
		t.Fatalf("第二次备份: %v", err)
	}

	backups, err := st.Backups()
	if err != nil {
		t.Fatalf("Backups: %v", err)
	}
	// 两次调用要么落在同一秒（走序号后缀），要么跨秒（时间戳不同）；两种情况都该是两份。
	if len(backups) != 2 {
		t.Fatalf("应有 2 份备份，实际 %d: %+v", len(backups), backups)
	}
	contents := map[string]bool{}
	for _, b := range backups {
		raw, err := os.ReadFile(b.Path)
		if err != nil {
			t.Fatalf("读备份 %s: %v", b.Path, err)
		}
		contents[string(raw)] = true
	}
	if !contents["v1"] || !contents["v2"] {
		t.Fatalf("两份备份的内容应分别是 v1 与 v2，实际 %v", contents)
	}
}

// TestAttachDoesNotCreateDirectories 只读绑定不产生任何副作用；Open 才建目录。
func TestAttachDoesNotCreateDirectories(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "data")

	st, err := Attach(dir)
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("Attach 不该创建数据目录，实际 err=%v", err)
	}
	stats, err := st.Stats() // 库还没建：按空库处理，而不是报错
	if err != nil || stats != (Stats{}) {
		t.Fatalf("空库统计 = %+v, %v", stats, err)
	}

	if _, err := Open(dir); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if st, err := os.Stat(filepath.Join(dir, SkillsDirName)); err != nil || !st.IsDir() {
		t.Fatalf("Open 应创建 skills 子目录，实际 err=%v", err)
	}
}

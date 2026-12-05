package skillmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"blackbear/internal/model"
)

// hasCode 报告 issue 列表里是否出现某个稳定码。
func hasCode(issues []model.Issue, code string) bool {
	for _, it := range issues {
		if it.Code == code {
			return true
		}
	}
	return false
}

// findCode 返回第一个匹配码的 issue。
func findCode(issues []model.Issue, code string) (model.Issue, bool) {
	for _, it := range issues {
		if it.Code == code {
			return it, true
		}
	}
	return model.Issue{}, false
}

// TestParseSkillNormal 覆盖验收①"frontmatter 正常"。
func TestParseSkillNormal(t *testing.T) {
	src := []byte("---\nname: my-skill\ndescription: 处理 PDF 的规范\n---\n\n正文内容在下面。\n")

	name, desc, body, issues, err := ParseSkill(src)
	if err != nil {
		t.Fatalf("正常文件不应返回错误: %v", err)
	}
	if name != "my-skill" {
		t.Fatalf("name = %q, 期望 my-skill", name)
	}
	if desc != "处理 PDF 的规范" {
		t.Fatalf("description = %q", desc)
	}
	if !strings.Contains(body, "正文内容在下面") {
		t.Fatalf("body 未取到正文: %q", body)
	}
	if len(issues) != 0 {
		t.Fatalf("正常文件不应产生 issue,实际: %+v", issues)
	}
}

// TestParseSkillMissingName 覆盖验收①"缺 name":解析本身不报错,
// 但校验阶段必须给出 skill.name_missing。
func TestParseSkillMissingName(t *testing.T) {
	src := []byte("---\ndescription: 只有描述没有名字\n---\n\n这里有足够长的正文,足以通过正文长度检查。\n")

	name, _, _, _, err := ParseSkill(src)
	if err != nil {
		t.Fatalf("缺 name 不应是硬错误: %v", err)
	}
	if name != "" {
		t.Fatalf("name 应为空,实际 %q", name)
	}

	sk := model.Skill{ID: "x", Name: name, Description: "只有描述没有名字", Body: "这里有足够长的正文,足以通过正文长度检查。"}
	issues := Validate(sk)
	if !hasCode(issues, CodeNameMissing) {
		t.Fatalf("应报 %s,实际: %+v", CodeNameMissing, issues)
	}
	if it, ok := findCode(issues, CodeNameMissing); ok && it.Level != model.LevelError {
		t.Fatalf("%s 应为 error 级,实际 %s", CodeNameMissing, it.Level)
	}
}

// TestParseSkillQuoted 覆盖验收①"带引号":双引号去引号并还原 \",单引号同理;
// 引号内的 # 不当注释。
func TestParseSkillQuoted(t *testing.T) {
	src := []byte("---\nname: \"quoted-skill\"\ndescription: \"a \\\"has\\\" b # 不是注释\"\n---\nbody\n")

	name, desc, _, issues, err := ParseSkill(src)
	if err != nil {
		t.Fatalf("parse 失败: %v", err)
	}
	if name != "quoted-skill" {
		t.Fatalf("name = %q, 期望 quoted-skill", name)
	}
	if desc != `a "has" b # 不是注释` {
		t.Fatalf("带引号的值解析不对: %q", desc)
	}
	if len(issues) != 0 {
		t.Fatalf("带引号不应产生 issue,实际: %+v", issues)
	}
}

// TestParseSkillSingleQuoted 覆盖单引号与行尾注释的组合。
func TestParseSkillSingleQuoted(t *testing.T) {
	src := []byte("---\nname: 'sq'\ndescription: plain value  # 行尾注释\n---\nbody\n")

	name, desc, _, _, err := ParseSkill(src)
	if err != nil {
		t.Fatalf("parse 失败: %v", err)
	}
	if name != "sq" {
		t.Fatalf("name = %q, 期望 sq", name)
	}
	if desc != "plain value" {
		t.Fatalf("行尾注释未被剥掉: %q", desc)
	}
}

// TestParseSkillBOM 覆盖验收①"带 BOM":必须报 skill.bom(warn),且 BOM 不能
// 污染 name 的解析(否则首行 --- 判不出来)。
func TestParseSkillBOM(t *testing.T) {
	src := append([]byte{0xEF, 0xBB, 0xBF}, []byte("---\nname: bom-skill\ndescription: 带 BOM 的文件\n---\nbody\n")...)

	name, desc, _, issues, err := ParseSkill(src)
	if err != nil {
		t.Fatalf("parse 失败: %v", err)
	}
	if name != "bom-skill" {
		t.Fatalf("BOM 不该污染 name,实际 %q", name)
	}
	if desc != "带 BOM 的文件" {
		t.Fatalf("description = %q", desc)
	}
	if !hasCode(issues, CodeBOM) {
		t.Fatalf("应报 %s,实际: %+v", CodeBOM, issues)
	}
	if it, ok := findCode(issues, CodeBOM); ok && it.Level != model.LevelWarn {
		t.Fatalf("%s 应为 warn 级,实际 %s", CodeBOM, it.Level)
	}
}

// TestParseSkillNoFrontmatter 覆盖验收①"完全无 frontmatter":给 error 级 issue,
// 不返回硬错误,并把整段内容当成 body。
func TestParseSkillNoFrontmatter(t *testing.T) {
	src := []byte("# 只是一个普通 Markdown\n\n没有 frontmatter。\n")

	name, desc, body, issues, err := ParseSkill(src)
	if err != nil {
		t.Fatalf("无 frontmatter 不应是硬错误: %v", err)
	}
	if name != "" || desc != "" {
		t.Fatalf("无 frontmatter 时 name/desc 应为空,实际 %q / %q", name, desc)
	}
	if !strings.Contains(body, "普通 Markdown") {
		t.Fatalf("无 frontmatter 时整段应作为 body,实际: %q", body)
	}
	found := false
	for _, it := range issues {
		if it.Level == model.LevelError && strings.Contains(it.Message, "frontmatter") {
			found = true
		}
	}
	if !found {
		t.Fatalf("应有 error 级 frontmatter issue,实际: %+v", issues)
	}
}

// TestParseSkillUnclosedFrontmatter 覆盖缺闭合 --- 的边界。
func TestParseSkillUnclosedFrontmatter(t *testing.T) {
	src := []byte("---\nname: unclosed\ndescription: 没有闭合\n\n后面还有正文\n")

	_, _, _, issues, err := ParseSkill(src)
	if err != nil {
		t.Fatalf("不应是硬错误: %v", err)
	}
	found := false
	for _, it := range issues {
		if it.Level == model.LevelError {
			found = true
		}
	}
	if !found {
		t.Fatalf("缺闭合 --- 应报 error,实际: %+v", issues)
	}
}

// TestParseSkillUnknownKeyIsInfo 覆盖"其余键忽略但记 info"。
func TestParseSkillUnknownKeyIsInfo(t *testing.T) {
	src := []byte("---\nname: k\ndescription: d\nlicense: MIT\nversion: 1.0\n---\nbody\n")

	_, _, _, issues, err := ParseSkill(src)
	if err != nil {
		t.Fatalf("parse 失败: %v", err)
	}
	infoCount := 0
	for _, it := range issues {
		if it.Level == model.LevelInfo {
			infoCount++
		}
		if it.Level == model.LevelError {
			t.Fatalf("未知键不该是 error: %+v", it)
		}
	}
	if infoCount < 2 {
		t.Fatalf("两个未知键应各记一条 info,实际 %d 条: %+v", infoCount, issues)
	}
}

// TestParseSkillBlockScalarIsInfo 覆盖"| / > 块标量只记 info,不解析多行值"。
func TestParseSkillBlockScalarIsInfo(t *testing.T) {
	src := []byte("---\nname: bs\ndescription: |\n  第一行\n  第二行\n---\nbody\n")

	_, desc, _, issues, err := ParseSkill(src)
	if err != nil {
		t.Fatalf("parse 失败: %v", err)
	}
	if desc != "" {
		t.Fatalf("块标量应按空值处理,实际 %q", desc)
	}
	hasBlockInfo := false
	for _, it := range issues {
		if it.Level == model.LevelInfo && strings.Contains(it.Message, "块标量") {
			hasBlockInfo = true
		}
	}
	if !hasBlockInfo {
		t.Fatalf("应记一条块标量 info issue,实际: %+v", issues)
	}
}

// TestValidateDescriptionLong 覆盖 skill.description_long(warn, > 500 rune)。
func TestValidateDescriptionLong(t *testing.T) {
	long := strings.Repeat("字", MaxDescriptionRunes+1)
	sk := model.Skill{ID: "s", Name: "s", Description: long, Body: strings.Repeat("正", MinBodyRunes)}
	issues := Validate(sk)
	it, ok := findCode(issues, CodeDescriptionLong)
	if !ok {
		t.Fatalf("应报 %s,实际: %+v", CodeDescriptionLong, issues)
	}
	if it.Level != model.LevelWarn {
		t.Fatalf("%s 应为 warn,实际 %s", CodeDescriptionLong, it.Level)
	}

	// 恰好 500 rune 不该报。
	sk.Description = strings.Repeat("字", MaxDescriptionRunes)
	if hasCode(Validate(sk), CodeDescriptionLong) {
		t.Fatalf("恰好 %d rune 不应报长描述", MaxDescriptionRunes)
	}
}

// TestValidateDescriptionMissing 覆盖 skill.description_missing(error)。
func TestValidateDescriptionMissing(t *testing.T) {
	sk := model.Skill{ID: "s", Name: "s", Description: "", Body: strings.Repeat("正", MinBodyRunes)}
	issues := Validate(sk)
	it, ok := findCode(issues, CodeDescriptionMissing)
	if !ok {
		t.Fatalf("应报 %s,实际: %+v", CodeDescriptionMissing, issues)
	}
	if it.Level != model.LevelError {
		t.Fatalf("%s 应为 error,实际 %s", CodeDescriptionMissing, it.Level)
	}
}

// TestValidateIDMismatch 覆盖 skill.id_mismatch(warn):目录名与归一化 name 不一致。
func TestValidateIDMismatch(t *testing.T) {
	sk := model.Skill{
		ID:          "wrong-dir",
		Name:        "PDF Tools",
		Description: "d",
		Body:        strings.Repeat("正", MinBodyRunes),
	}
	issues := Validate(sk)
	if !hasCode(issues, CodeIDMismatch) {
		t.Fatalf("应报 %s,实际: %+v", CodeIDMismatch, issues)
	}

	// 归一化后一致的目录名不该报。
	sk.ID = NormalizeID(sk.Name)
	if hasCode(Validate(sk), CodeIDMismatch) {
		t.Fatalf("目录名与归一化 name 一致时不该报 %s", CodeIDMismatch)
	}
}

// TestValidateBodyEmpty 覆盖 skill.body_empty(warn):正文 < 20 字符。
func TestValidateBodyEmpty(t *testing.T) {
	sk := model.Skill{ID: "s", Name: "s", Description: "d", Body: "太短"}
	issues := Validate(sk)
	if !hasCode(issues, CodeBodyEmpty) {
		t.Fatalf("应报 %s,实际: %+v", CodeBodyEmpty, issues)
	}
	// 空白正文同样算空。
	sk.Body = "   \n\t  "
	if !hasCode(Validate(sk), CodeBodyEmpty) {
		t.Fatalf("纯空白正文应报 %s", CodeBodyEmpty)
	}
}

// TestValidateBOMFromFile 覆盖 skill.bom 由文件实测得来(而非内存猜测)。
func TestValidateBOMFromFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "SKILL.md")
	src := append([]byte{0xEF, 0xBB, 0xBF}, []byte("---\nname: s\ndescription: d\n---\n")...)
	if err := os.WriteFile(path, src, 0o644); err != nil {
		t.Fatalf("写文件失败: %v", err)
	}

	sk := model.Skill{ID: "s", Name: "s", Description: "d", Body: strings.Repeat("正", MinBodyRunes), Path: path}
	if !hasCode(Validate(sk), CodeBOM) {
		t.Fatalf("带 BOM 的文件应报 %s", CodeBOM)
	}
}

// TestNormalizeID 覆盖 id 归一化规则(小写 kebab)。
func TestNormalizeID(t *testing.T) {
	cases := map[string]string{
		"PDF Tools":     "pdf-tools",
		"foo_bar":       "foo-bar",
		"  Foo--Bar  ":  "foo-bar",
		"SKILL.v2 Test": "skillv2-test",
		"":              "",
		"中文技能":          "中文技能",
	}
	for in, want := range cases {
		if got := NormalizeID(in); got != want {
			t.Fatalf("NormalizeID(%q) = %q, 期望 %q", in, got, want)
		}
	}
}

// TestParseFileEndToEnd 覆盖 ParseFile 把解析与校验串起来,且 BOM issue 不重复。
func TestParseFileEndToEnd(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pdf-tools", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	src := append([]byte{0xEF, 0xBB, 0xBF}, []byte("---\nname: pdf-tools\ndescription: 处理 PDF\n---\n"+strings.Repeat("正文", 20)+"\n")...)
	if err := os.WriteFile(path, src, 0o644); err != nil {
		t.Fatalf("写文件失败: %v", err)
	}

	sk, err := ParseFile(path, dir, "pdf-tools")
	if err != nil {
		t.Fatalf("ParseFile 失败: %v", err)
	}
	if sk.Name != "pdf-tools" {
		t.Fatalf("Name = %q", sk.Name)
	}
	if sk.Size != int64(len(src)) {
		t.Fatalf("Size = %d, 期望 %d", sk.Size, len(src))
	}
	if sk.Path != path {
		t.Fatalf("Path = %q", sk.Path)
	}

	bomCount := 0
	for _, it := range sk.Issues {
		if it.Code == CodeBOM {
			bomCount++
		}
	}
	if bomCount != 1 {
		t.Fatalf("BOM issue 应恰好 1 条(去重后),实际 %d 条: %+v", bomCount, sk.Issues)
	}
}

// TestRepositorySkillPassesOwnValidator 用本包的规则校验仓库自带的
// .agents/skills/black-bear/SKILL.md:工具/流程文档自己必须先过校验,
// 否则别人导入它时会看到一堆 error。
func TestRepositorySkillPassesOwnValidator(t *testing.T) {
	root := filepath.Join("..", "..", ".agents", "skills")
	path := filepath.Join(root, "black-bear", "SKILL.md")

	sk, err := ParseFile(path, root, "black-bear")
	if err != nil {
		t.Fatalf("读取仓库自带 SKILL.md 失败: %v", err)
	}
	if sk.Name != "black-bear" {
		t.Errorf("name = %q, 期望 black-bear", sk.Name)
	}
	if sk.Description == "" {
		t.Error("description 不能为空")
	}
	for _, it := range sk.Issues {
		if it.Level == model.LevelError {
			t.Errorf("自带 SKILL.md 有 error 级 issue: [%s] %s", it.Code, it.Message)
		}
	}
}

// TestParseFileReportsEveryUnknownKey frontmatter 里每个不认识的键都要各报一条 info。
// 旧实现按 (level, code) 去重,只会留下第一个:修掉一个又冒出一个,像在打地鼠。
func TestParseFileReportsEveryUnknownKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "SKILL.md")
	body := "---\nname: multi\ndescription: d\nversion: 1\nlicense: MIT\n---\n" +
		strings.Repeat("正文内容。", 10) + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("写文件: %v", err)
	}

	sk, err := ParseFile(path, dir, "multi")
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
	var unknown []string
	for _, it := range sk.Issues {
		if it.Code == codeUnknownKey {
			unknown = append(unknown, it.Message)
		}
	}
	if len(unknown) != 2 {
		t.Fatalf("version 与 license 应各报一条 unknown_key,实际 %d 条: %v", len(unknown), unknown)
	}
	for _, it := range sk.Issues {
		if it.Code == CodeBOM {
			t.Fatalf("没有 BOM 的文件不该报 %s: %+v", CodeBOM, sk.Issues)
		}
	}
}

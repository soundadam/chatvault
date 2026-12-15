package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestWrapCJK(t *testing.T) {
	texts := []string{
		"按下回车开始设置，完成后可以同步聊天列表并选择要保存的会话。",
		"Press enter 开始设置微信账号（v4.1.15），然后按 s 同步。",
		"中文（括号）测试，标点符号。“引号”结尾。《书名》！",
		"Connect a messaging app on this Mac to start your vault.",
		"supercalifragilisticexpialidocious 很长的英文单词",
	}
	for _, s := range texts {
		for w := 1; w <= 40; w++ {
			lines := Wrap(s, w)
			for _, l := range lines {
				if lw := ansi.StringWidth(l); lw > max(w, 2) {
					t.Fatalf("w=%d: %q is %d cells:\n%s", w, l, lw, strings.Join(lines, "\n"))
				}
				if w >= 8 && l != "" && strings.ContainsRune("，。、；：？！）」』”’》", []rune(l)[0]) {
					t.Errorf("w=%d: line starts with a closing mark: %q", w, l)
				}
				if w >= 4 && l != "" && strings.ContainsRune("（「『“‘《", []rune(l)[len([]rune(l))-1]) {
					t.Errorf("w=%d: line ends with an opening mark: %q", w, l)
				}
			}
			strip := func(x string) string { return strings.ReplaceAll(x, " ", "") }
			if got := strip(strings.Join(lines, "")); got != strip(s) {
				t.Fatalf("w=%d lost text: %q", w, got)
			}
		}
	}
	if got := Wrap("one two three", 7); strings.Join(got, "|") != "one two|three" {
		t.Errorf("English wrap = %q", got)
	}
	if got := Wrap("同步聊天列表", 5); strings.Join(got, "|") != "同步|聊天|列表" {
		t.Errorf("CJK wrap = %q", got)
	}
	if got := Wrap("a\nb", 10); len(got) != 2 {
		t.Errorf("paragraphs = %q", got)
	}
}

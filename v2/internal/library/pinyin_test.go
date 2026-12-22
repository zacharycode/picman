package library

import (
	"strings"
	"testing"
)

func TestPinyinForms(t *testing.T) {
	cases := []struct{ in, ini, full string }{
		{"图片素材", "tpsc", "tupiansucai"},
		{"重庆", "cq", "chongqing"},
		{"银行卡", "yhk", "yinhangka"},
		{"重新设计", "cxsj", "chongxinsheji"},
		{"成长记录", "czjl", "chengzhangjilu"},
		{"长图", "ct", "changtu"},
		{"长方形", "cfx", "changfangxing"},
		{"绿色", "ls", "lvse"},
		{"Logo 设计-v2", "logo sj v2", "logo sheji v2"},
		{"banner", "", ""},
	}
	for _, c := range cases {
		ini, full := pinyinForms(c.in)
		if ini != c.ini || full != c.full {
			t.Errorf("pinyinForms(%q) = %q, %q; want %q, %q", c.in, ini, full, c.ini, c.full)
		}
	}
}

func TestPinyinTableCoversAllCJK(t *testing.T) {
	if len(pinyinTable) != (cjkEnd-cjkStart+1)*2 {
		t.Fatalf("table has %d bytes", len(pinyinTable))
	}
	missing := 0
	for r := rune(cjkStart); r <= cjkEnd; r++ {
		if syllableOf(r) == "" {
			missing++
		}
	}
	if missing > 20 {
		t.Fatalf("%d characters have no reading", missing)
	}
	for k, v := range pinyinPhrases {
		if len([]rune(k)) != len(strings.Fields(v)) {
			t.Errorf("phrase %q has %d readings %q", k, len(strings.Fields(v)), v)
		}
	}
}

func TestMatchQueryOrPinyin(t *testing.T) {
	for _, q := range []string{"图片", "tp", "tupian", "TuPian", "sc tp"} {
		if !MatchQueryOrPinyin("图片素材", q) {
			t.Errorf("%q should match 图片素材", q)
		}
	}
	if MatchQueryOrPinyin("图片素材", "zq") {
		t.Errorf("zq must not match")
	}
}

func TestPinyinSearchSkipsNotes(t *testing.T) {
	ps := buildPinyinSearch("hero.png", "/首页", "这是一段很长的中文备注内容", []string{"主视觉"})
	if !strings.Contains(ps, "sy") || !strings.Contains(ps, "shouye") || !strings.Contains(ps, "zsj") || !strings.Contains(ps, "zhushijue") {
		t.Fatalf("folder/tag pinyin missing: %q", ps)
	}
	if strings.Contains(ps, "zsyd") {
		t.Fatalf("note pinyin must not be indexed: %q", ps)
	}
}

func BenchmarkPinyinForms(b *testing.B) {
	for b.Loop() {
		pinyinForms("2024 春季 首页主视觉 重新设计 v3.png")
	}
}

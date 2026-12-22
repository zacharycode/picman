package library

import (
	_ "embed"
	"encoding/binary"
	"strings"
)

const (
	cjkStart = 0x4E00
	cjkEnd   = 0x9FA5
)

// pinyinTable holds, for every CJK Unified Ideograph U+4E00..U+9FA5, a little-endian
// uint16 index into pinyinSyllables: its most common toneless Mandarin reading, from
// the macOS ICU Han-Latin transform (regenerate with pinyingen). 41 KB, zero CGo.
//
//go:embed pinyin_table.bin
var pinyinTable []byte

// syllableOf returns the default toneless reading of r, or "" for non-CJK runes.
func syllableOf(r rune) string {
	if r < cjkStart || r > cjkEnd {
		return ""
	}
	i := int(r-cjkStart) * 2
	if i+1 >= len(pinyinTable) {
		return ""
	}
	return pinyinSyllables[binary.LittleEndian.Uint16(pinyinTable[i:])]
}

// pinyinPhrases fixes common words whose characters have several readings and
// whose default per-character reading is wrong (重庆 is chong qing, not zhong qing).
// Longest match wins. Readings are space-separated, one per character.
var pinyinPhrases = map[string]string{
	// 重 chong
	"重庆": "chong qing", "重新": "chong xin", "重复": "chong fu", "重做": "chong zuo", "重置": "chong zhi",
	"重命名": "chong ming ming", "重建": "chong jian", "重启": "chong qi", "重来": "chong lai", "重叠": "chong die",
	"重绘": "chong hui", "重写": "chong xie", "重排": "chong pai", "重制": "chong zhi", "重影": "chong ying",
	"重阳": "chong yang", "双重": "shuang chong",
	// 行 hang
	"银行": "yin hang", "行业": "hang ye", "一行": "yi hang", "单行": "dan hang", "多行": "duo hang",
	"换行": "huan hang", "行距": "hang ju", "行高": "hang gao", "行列": "hang lie", "同行": "tong hang",
	"排行": "pai hang", "行情": "hang qing", "外行": "wai hang", "内行": "nei hang", "首行": "shou hang",
	// 长 zhang
	"成长": "cheng zhang", "长大": "zhang da", "生长": "sheng zhang", "校长": "xiao zhang", "部长": "bu zhang",
	"家长": "jia zhang", "增长": "zeng zhang", "组长": "zu zhang", "队长": "dui zhang", "院长": "yuan zhang",
	"市长": "shi zhang", "班长": "ban zhang", "董事长": "dong shi zhang", "船长": "chuan zhang",
	// 乐 yue
	"音乐": "yin yue", "乐器": "yue qi", "乐队": "yue dui", "乐谱": "yue pu", "乐团": "yue tuan",
	"乐曲": "yue qu", "声乐": "sheng yue", "器乐": "qi yue", "民乐": "min yue",
	// 朝 chao
	"朝阳": "chao yang", "朝代": "chao dai", "朝鲜": "chao xian", "王朝": "wang chao", "朝向": "chao xiang",
	// 还 huan
	"还原": "huan yuan", "归还": "gui huan", "还款": "huan kuan", "偿还": "chang huan",
	// 调 tiao
	"调整": "tiao zheng", "调色": "tiao se", "调节": "tiao jie", "调试": "tiao shi", "调和": "tiao he",
	"色调": "se diao", "调色板": "tiao se ban", "协调": "xie tiao", "空调": "kong tiao", "微调": "wei tiao",
	// 角 jue
	"角色": "jue se", "主角": "zhu jue", "配角": "pei jue", "名角": "ming jue",
	// 地名
	"厦门": "xia men", "西藏": "xi zang", "蚌埠": "beng bu", "六安": "lu an", "丽水": "li shui",
	"东莞": "dong guan", "番禺": "pan yu", "铅山": "yan shan", "台州": "tai zhou", "天台": "tian tai",
	// 藏 zang
	"宝藏": "bao zang", "藏族": "zang zu", "藏青": "zang qing",
	// 其他常见多音词
	"曝光": "bao guang", "模样": "mu yang", "模板": "mu ban", "模具": "mu ju", "了解": "liao jie",
	"便宜": "pian yi", "处理": "chu li", "处境": "chu jing", "参差": "cen ci", "差异": "cha yi",
	"差距": "cha ju", "出差": "chu chai", "传记": "zhuan ji", "自传": "zi zhuan", "曾经": "ceng jing",
	"降落": "jiang luo", "投降": "tou xiang", "单于": "chan yu", "快乐": "kuai le", "长城": "chang cheng",
	"长沙": "chang sha", "长江": "chang jiang", "长图": "chang tu", "背包": "bei bao", "背景": "bei jing",
	"数据": "shu ju", "数字": "shu zi", "头发": "tou fa", "发型": "fa xing", "理发": "li fa",
	"好奇": "hao qi", "爱好": "ai hao", "喜好": "xi hao", "睡觉": "shui jiao", "午觉": "wu jiao",
	"觉得": "jue de", "感觉": "gan jue", "视觉": "shi jue", "听觉": "ting jue", "味觉": "wei jue",
	"会计": "kuai ji", "薄荷": "bo he", "解数": "xie shu", "姓解": "xing xie", "尽管": "jin guan",
	"兴趣": "xing qu", "高兴": "gao xing", "看守": "kan shou", "强迫": "qiang po", "勉强": "mian qiang",
	"率领": "shuai ling", "效率": "xiao lv", "比率": "bi lv", "频率": "pin lv", "似的": "shi de",
	"相片": "xiang pian", "照相": "zhao xiang", "首相": "shou xiang", "宰相": "zai xiang",
	"大夫": "dai fu", "落枕": "lao zhen", "落下": "la xia", "露脸": "lou lian", "露面": "lou mian",
	"血淋淋": "xie lin lin", "转动": "zhuan dong", "旋转": "xuan zhuan", "中奖": "zhong jiang",
	"种植": "zhong zhi", "种地": "zhong di", "应该": "ying gai", "答应": "da ying", "供应": "gong ying",
	"空白": "kong bai", "空间": "kong jian", "空闲": "kong xian", "填空": "tian kong", "卡片": "ka pian",
	"关卡": "guan qia", "发卡": "fa qia", "压轴": "ya zhou", "给予": "ji yu", "供给": "gong ji",
}

// maxPhraseRunes is the longest key in pinyinPhrases, in runes.
var maxPhraseRunes = func() int {
	n := 0
	for k := range pinyinPhrases {
		n = max(n, len([]rune(k)))
	}
	return n
}()

// pinyinSyllablesOf returns one reading per rune of s ("" for non-CJK runes),
// applying phrase overrides for polyphonic words.
func pinyinSyllablesOf(rs []rune) []string {
	out := make([]string, len(rs))
	for i := 0; i < len(rs); {
		matched := false
		if syllableOf(rs[i]) != "" {
			for n := min(maxPhraseRunes, len(rs)-i); n >= 2; n-- {
				if py, ok := pinyinPhrases[string(rs[i:i+n])]; ok {
					parts := strings.Fields(py)
					if len(parts) == n {
						copy(out[i:], parts)
						i += n
						matched = true
						break
					}
				}
			}
		}
		if !matched {
			out[i] = syllableOf(rs[i])
			i++
		}
	}
	return out
}

func hasNonASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return true
		}
	}
	return false
}

// pinyinForms returns the initials ("tpsc") and full pinyin ("tupiansucai") of s.
// Latin letters and digits are kept; separators become spaces. Both are "" when s
// has no CJK.
func pinyinForms(s string) (initials, full string) {
	if !hasNonASCII(s) {
		return "", ""
	}
	rs := []rune(s)
	syl := pinyinSyllablesOf(rs)
	var ini, fb strings.Builder
	ini.Grow(len(rs))
	fb.Grow(len(rs) * 3)
	hasCJK := false
	for i, r := range rs {
		switch {
		case syl[i] != "":
			hasCJK = true
			ini.WriteByte(syl[i][0])
			fb.WriteString(syl[i])
		case r >= 'A' && r <= 'Z':
			ini.WriteByte(byte(r + ('a' - 'A')))
			fb.WriteByte(byte(r + ('a' - 'A')))
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			ini.WriteByte(byte(r))
			fb.WriteByte(byte(r))
		case r == ' ' || r == '/' || r == '-' || r == '_' || r == '.':
			if ini.Len() > 0 {
				ini.WriteByte(' ')
				fb.WriteByte(' ')
			}
		}
	}
	if !hasCJK {
		return "", ""
	}
	return strings.TrimSpace(ini.String()), strings.TrimSpace(fb.String())
}

// PinyinInitials returns the lowercase Pinyin initials of s ("图片素材" → "tpsc"),
// keeping ASCII letters and digits; "" when s contains no CJK.
func PinyinInitials(s string) string {
	ini, _ := pinyinForms(s)
	return ini
}

// PinyinFull returns the toneless full Pinyin of s ("图片素材" → "tupiansucai").
func PinyinFull(s string) string {
	_, full := pinyinForms(s)
	return full
}

// MatchQueryOrPinyin checks whether text, its Pinyin initials or its full Pinyin
// contains every whitespace-separated token of query.
func MatchQueryOrPinyin(text, query string) bool {
	q := normalized(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	lower := normalized(text)
	ini, full := pinyinForms(text)
	for _, tok := range strings.Fields(q) {
		if !strings.Contains(lower, tok) && (ini == "" || !strings.Contains(ini, tok)) && (full == "" || !strings.Contains(full, tok)) {
			return false
		}
	}
	return true
}

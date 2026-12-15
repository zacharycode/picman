package uiapp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"image/jpeg"
	"io"
	"net/http"
	"net/url"
	"picman/internal/darwin"
	"strings"
	"time"
)

func requestOCR(ctx context.Context, endpoint, path, language, key string) (string, error) {
	if strings.TrimSpace(key) == "" {
		return "", errors.New("请在偏好设置中填写 OCR.space API Key")
	}
	var b bytes.Buffer
	for _, edge := range []int{2048, 1600, 1280, 960} {
		img, err := darwin.DecodeThumbnail(path, edge)
		if err != nil {
			return "", err
		}
		b.Reset()
		if err = jpeg.Encode(&b, img, &jpeg.Options{Quality: 85}); err != nil {
			return "", err
		}
		if b.Len() < 1000000 {
			break
		}
	}
	form := url.Values{"language": {language}, "isOverlayRequired": {"false"}, "detectOrientation": {"true"}, "scale": {"true"}, "OCREngine": {"1"}, "base64Image": {"data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b.Bytes())}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("apikey", strings.TrimSpace(key))
	client := http.Client{Timeout: 40 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("OCR.space HTTP %d", res.StatusCode)
	}
	var body struct {
		ParsedResults         []struct{ ParsedText string }
		IsErroredOnProcessing bool
		ErrorMessage          any
	}
	if err = json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&body); err != nil {
		return "", err
	}
	if body.IsErroredOnProcessing {
		return "", fmt.Errorf("OCR.space %v", body.ErrorMessage)
	}
	var lines []string
	for _, p := range body.ParsedResults {
		if str := strings.TrimSpace(strings.ReplaceAll(p.ParsedText, "\r\n", "\n")); str != "" {
			lines = append(lines, str)
		}
	}
	return strings.Join(lines, "\n"), nil
}
func (a *AppState) StartVisionOCRForIndex(idx int) {
	if a.catalog == nil || idx < 0 || idx >= len(a.catalog.Assets) || a.ctx == nil {
		return
	}
	r := a.catalog.Assets[idx]
	a.ocrID = r.ID
	a.ocrSeq++
	seq, ctx := a.ocrSeq, a.ctx
	a.ocrRunning.Set(true)
	a.ocrError.Set("")
	a.ocrText.Set("")
	a.activeModal.Set(ModalOCR)
	lang := "chs"
	for code, label := range languageLabels {
		if a.ocrLanguage.Peek() == label {
			lang = code
		}
	}
	key, cloud := a.ocrKey.Peek(), a.cloudOCR.Peek()
	req, cancel := context.WithCancel(context.Background())
	a.ocrCancel = cancel
	go func() {
		defer cancel()
		start := time.Now()
		var text string
		var err error
		if cloud {
			text, err = requestOCR(req, "https://api.ocr.space/parse/image", r.SourcePath, lang, key)
		} else {
			text, err = darwin.RecognizeText(r.SourcePath)
		}
		elapsed := time.Since(start).Milliseconds()
		ctx.Post(func() {
			if seq != a.ocrSeq {
				return
			}
			a.ocrElapsedMs = elapsed
			if err != nil {
				a.ocrError.Set("识别失败：" + err.Error())
			} else if strings.TrimSpace(text) == "" {
				a.ocrError.Set("未在图片中识别到文字")
			} else {
				a.ocrText.Set(text)
			}
			a.ocrRunning.Set(false)
		})
	}()
}
func (a *AppState) appendOCR() {
	if a.catalog == nil {
		return
	}
	idx := a.catalog.FindIndexByID(a.ocrID)
	if idx < 0 {
		a.Toast("源图片已移动，请重新识别")
		return
	}
	text := strings.TrimSpace(a.ocrText.Peek())
	if text == "" {
		return
	}
	next := strings.TrimSpace(a.catalog.Assets[idx].Note + "\n" + text)
	if err := a.catalog.SetNote(idx, next); err != nil {
		a.Toast(err.Error())
		return
	}
	if a.noteAssetID == a.ocrID {
		a.noteDraft.Set(next)
	}
	a.closeDialog()
	a.saveCatalog(a.catalog)
	a.RecomputeFilter()
	a.Toast("已追加到素材备注")
}
func (a *AppState) modalOCR() {
	a.modalCard(460, func() {
		line(func() {
			ui.Text("识别文字").Style(s.FontSize(14), s.FontWeight(s.Weight(600)))
			ui.Spacer()
			a.IconBtn("X", "", "关闭识别", nil, a.closeDialog)
		})
		if a.cloudOCR.Peek() {
			hint("OCR.space · " + a.ocrLanguage.Peek())
		} else {
			hint("Apple Vision · 本机识别")
		}
		ui.Show(a.ocrRunning, func() { line(func() { ui.Spinner(); ui.Text("正在识别文字…").Style(s.FontSize(12)) }) })
		ui.Show(func() bool { return !a.ocrRunning.Get() }, func() {
			if msg := a.ocrError.Peek(); msg != "" {
				hint(msg)
			} else {
				hint(fmt.Sprintf("识别耗时 %d ms", a.ocrElapsedMs))
			}
			ui.TextArea(a.ocrText).Label("识别结果").Style(s.Width(s.Fill), s.Height(195), s.FontSize(13))
		})
		disabled := func() bool { return a.ocrRunning.Get() || strings.TrimSpace(a.ocrText.Get()) == "" }
		line(func() {
			a.action("重试", "RefreshCw", func() {
				if a.catalog != nil {
					a.StartVisionOCRForIndex(a.catalog.FindIndexByID(a.ocrID))
				}
			}).Disabled(a.ocrRunning)
			ui.Spacer()
			a.action("复制文字", "Copy", func() { a.ctx.WriteClipboard(a.ocrText.Peek()); a.Toast("已复制识别结果") }).Disabled(disabled)
			a.action("追加到备注", "Plus", a.appendOCR).Disabled(disabled)
			ui.PrimaryButton("关闭").OnClick(a.closeDialog)
		})
	})
}

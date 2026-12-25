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

// StartVisionOCRForIndex ALWAYS starts with fast, private, offline Apple Vision first.
// Cloud OCR (OCR.space) is only invoked on demand for the current image when the user
// clicks "OCR.space 在线补充" inside the OCR modal as a fallback for inaccurate local results.
func (a *AppState) StartVisionOCRForIndex(idx int) {
	a.startOCRForIndex(idx, false)
}

func (a *AppState) StartCloudOCRForIndex(idx int) {
	a.startOCRForIndex(idx, true)
}

func (a *AppState) startOCRForIndex(idx int, useCloud bool) {
	if a.catalog == nil || idx < 0 || idx >= len(a.catalog.Assets) || a.ctx == nil {
		return
	}
	r := a.catalog.Assets[idx]
	a.ocrID = r.ID
	a.ocrSeq++
	seq, ctx := a.ocrSeq, a.ctx
	a.ocrUsingCloud.Set(useCloud)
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
	key := a.ocrKey.Peek()
	req, cancel := context.WithCancel(context.Background())
	a.ocrCancel = cancel
	go func() {
		defer cancel()
		start := time.Now()
		var text string
		var err error
		if useCloud {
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
			if err == nil {
				a.rememberRecognizedText(r, strings.TrimSpace(text))
			}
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
		a.ToastError("写入备注", err)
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
	tok := a.tokens()
	a.modalCard(476, func() {
		line(func() {
			ui.Text("识别文字").Style(s.FontSize(fsTitle), s.FontWeight(wSemibold))
			ui.Spacer()
			a.IconBtn("X", "", "关闭识别", nil, a.closeDialog)
		})

		// Local-first Apple Vision + on-demand OCR.space fallback switcher for this single image
		ui.Row().
			Style(
				s.Width(s.Fill),
				s.Height(30),
				s.Padding(2),
				s.Gap(2),
				s.Align(s.Center),
				s.Radius(rSM),
				s.Background(tok.Surface2),
				s.BorderWidth(1),
				s.BorderColor(tok.Border),
			).
			Children(func() {
				seg := func(label string, cloud bool) {
					isActive := func() bool { return a.ocrUsingCloud.Get() == cloud }
					ui.Box().
						Label(label).
						Style(s.Width(0), s.Grow(1), s.Height(24), s.Radius(rSM), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), hoverFade).
						Style(s.Background(func() s.Color {
							if isActive() {
								return tok.Surface
							}
							return s.Color{}
						}), s.Shadow(func() s.BoxShadow {
							if isActive() {
								return s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, 0.10)}
							}
							return s.BoxShadow{}
						})).
						OnClick(func() {
							if a.catalog == nil || a.ocrRunning.Peek() {
								return
							}
							idx := a.catalog.FindIndexByID(a.ocrID)
							if idx < 0 {
								return
							}
							a.startOCRForIndex(idx, cloud)
						}).
						Children(func() {
							ui.Text(label).Style(s.FontSize(fsMeta), s.FontWeight(func() s.Weight {
								if isActive() {
									return wMedium
								}
								return wRegular
							}), s.TextColor(func() s.Color {
								if isActive() {
									return tok.TextStrong
								}
								return tok.Text2
							}))
						})
				}
				seg("Apple Vision 本机", false)
				seg("OCR.space 在线补充", true)
			})

		ui.Show(a.ocrRunning, func() {
			line(func() {
				ui.Spinner()
				ui.Text(func() string {
					if a.ocrUsingCloud.Get() {
						return "正在通过 OCR.space 在线补充识别…"
					}
					return "正在通过 Apple Vision 本机识别…"
				}).Style(s.FontSize(fsBody), s.TextColor(tok.Text2))
			})
		})
		ui.Show(func() bool { return !a.ocrRunning.Get() }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(func() string {
					if msg := a.ocrError.Get(); msg != "" {
						return msg
					}
					if a.ocrUsingCloud.Get() {
						return fmt.Sprintf("OCR.space (%s) · 耗时 %d ms", a.ocrLanguage.Get(), a.ocrElapsedMs)
					}
					return fmt.Sprintf("Apple Vision 本机 · 耗时 %d ms", a.ocrElapsedMs)
				}).Style(s.FontSize(fsMeta), s.TextColor(tok.Muted), s.Grow(1), s.SingleLine(true))

				ui.Show(func() bool {
					return a.ocrUsingCloud.Get() && strings.TrimSpace(a.ocrKey.Get()) == ""
				}, func() {
					ui.Text("前往配置 Key").
						Style(s.FontSize(fsMeta), s.TextColor(tok.Accent), s.Cursor(s.CursorPointer), s.NoShrink(true)).
						OnClick(func() {
							a.settingsTab.Set("about")
							a.OpenSettings()
						})
				})
			})
			ui.TextArea(a.ocrText).Label("识别结果").Style(s.Width(s.Fill), s.Height(190), s.FontSize(fsLabel))
		})
		disabled := func() bool { return a.ocrRunning.Get() || strings.TrimSpace(a.ocrText.Get()) == "" }
		line(func() {
			a.action("重试", "RefreshCw", func() {
				if a.catalog != nil {
					a.startOCRForIndex(a.catalog.FindIndexByID(a.ocrID), a.ocrUsingCloud.Peek())
				}
			}).Disabled(a.ocrRunning)
			ui.Spacer()
			a.action("复制文字", "Copy", func() { a.ctx.WriteClipboard(a.ocrText.Peek()); a.Toast("已复制识别结果") }).Disabled(disabled)
			a.action("追加到备注", "Plus", a.appendOCR).Disabled(disabled)
			ui.PrimaryButton("关闭").OnClick(a.closeDialog)
		})
	})
}

package aisub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	clients5Provider = iota
	googleProvider
	myMemoryProvider
)

const freeTranslateUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

var errTranslationCooling = errors.New("aisub: translation provider in cooldown")

type freeTranslator struct {
	http *http.Client

	mu            sync.RWMutex
	transCache    map[string]string
	transCooldown [3]time.Time
}

func newFreeTranslator(client *http.Client) *freeTranslator {
	return &freeTranslator{
		http:       client,
		transCache: make(map[string]string),
	}
}

func (c *freeTranslator) translateLines(ctx context.Context, lines []string, sourceLang, targetLang string) ([]string, error) {
	if len(lines) == 0 {
		return nil, nil
	}
	if targetLang == "" {
		targetLang = "zh-CN"
	}
	if sourceLang == "" {
		sourceLang = "en"
	}
	out := make([]string, len(lines))
	cachePrefix := sourceLang + "\x00" + targetLang + "\x00"
	var texts []string
	index := make(map[string]int)
	lineIndex := make([]int, len(lines))

	c.mu.RLock()
	for i, raw := range lines {
		text := strings.TrimSpace(raw)
		lineIndex[i] = -1
		if text == "" || ((targetLang == "zh" || strings.HasPrefix(strings.ToLower(targetLang), "zh-")) && isMostlyChinese(text)) {
			out[i] = text
			continue
		}
		if cached, ok := c.transCache[cachePrefix+text]; ok {
			out[i] = cached
			continue
		}
		idx, ok := index[text]
		if !ok {
			idx = len(texts)
			index[text] = idx
			texts = append(texts, text)
		}
		lineIndex[i] = idx
	}
	c.mu.RUnlock()
	if len(texts) == 0 {
		return out, nil
	}

	const batchSize, maxWorkers = 24, 6
	batches := (len(texts) + batchSize - 1) / batchSize
	translated := make([]string, len(texts))
	errs := make([]error, batches)
	workers := min(batches, maxWorkers)
	var group sync.WaitGroup
	for worker := range workers {
		group.Go(func() {
			for batch := worker; batch < batches && ctx.Err() == nil; batch += workers {
				start, end := batch*batchSize, min((batch+1)*batchSize, len(texts))
				result, err := c.translateBatch(ctx, texts[start:end], sourceLang, targetLang)
				copy(translated[start:end], result)
				errs[batch] = err
			}
		})
	}
	group.Wait()

	var anyTranslated bool
	c.mu.Lock()
	for i, text := range translated {
		if text != "" {
			anyTranslated = true
			if len(c.transCache) >= 4000 {
				clear(c.transCache)
			}
			c.transCache[cachePrefix+texts[i]] = text
		}
	}
	c.mu.Unlock()
	for i, idx := range lineIndex {
		if idx >= 0 && translated[idx] != "" {
			out[i] = translated[idx]
		}
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if !anyTranslated {
		for _, err := range errs {
			if err != nil {
				return out, err
			}
		}
	}
	return out, nil
}

func (c *freeTranslator) translateRequest(ctx context.Context, provider int, method, endpoint string, form url.Values) ([]byte, error) {
	c.mu.RLock()
	until := c.transCooldown[provider]
	c.mu.RUnlock()
	if time.Now().Before(until) {
		return nil, errTranslationCooling
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	}
	req.Header.Set("User-Agent", freeTranslateUA)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		now := time.Now()
		until := now.Add(time.Minute)
		if value := resp.Header.Get("Retry-After"); value != "" {
			if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
				until = now.Add(time.Duration(min(seconds, 3600)) * time.Second)
			} else if date, err := http.ParseTime(value); err == nil && date.After(now) {
				until = date
			}
		}
		c.mu.Lock()
		if until.After(c.transCooldown[provider]) {
			c.transCooldown[provider] = until
		}
		c.mu.Unlock()
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("aisub: translate HTTP %d", resp.StatusCode)
	}
	return body, err
}

func (c *freeTranslator) translateBatch(ctx context.Context, texts []string, sourceLang, targetLang string) ([]string, error) {
	lang := url.QueryEscape(targetLang)
	endpoint := "https://clients5.google.com/translate_a/t?client=dict-chrome-ex&sl=auto&tl=" + lang
	body, err := c.translateRequest(ctx, clients5Provider, http.MethodPost, endpoint, url.Values{"q": texts})
	if err == nil {
		if out, err := parseClients5TranslateReply(body, len(texts)); err == nil && len(out) == len(texts) {
			return out, nil
		}
	}

	joined := strings.Join(texts, "\n")
	if len(texts) == 1 || strings.Count(joined, "\n") == len(texts)-1 {
		endpoint = "https://translate.googleapis.com/translate_a/single?client=gtx&sl=auto&tl=" + lang + "&dt=t"
		body, err = c.translateRequest(ctx, googleProvider, http.MethodPost, endpoint, url.Values{"q": {joined}})
		if err == nil {
			if reply, err := parseGoogleTranslateReply(body); err == nil && reply != "" {
				if lines := translatedLines(reply, len(texts)); lines != nil {
					return lines, nil
				}
			}
		}
	}
	return c.translateMyMemory(ctx, texts, sourceLang, targetLang)
}

func translatedLines(reply string, count int) []string {
	if count == 1 {
		return []string{strings.TrimSpace(reply)}
	}
	lines := strings.Split(strings.ReplaceAll(reply, "\r\n", "\n"), "\n")
	if len(lines) != count {
		return nil
	}
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return lines
}

func (c *freeTranslator) translateMyMemory(ctx context.Context, texts []string, sourceLang, targetLang string) ([]string, error) {
	const maxChunk = 380
	out := make([]string, len(texts))
	var firstErr error
	for start := 0; start < len(texts); {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		end, size := start+1, len(texts[start])
		if !strings.ContainsAny(texts[start], "\r\n") {
			for end < len(texts) && size+1+len(texts[end]) <= maxChunk && !strings.ContainsAny(texts[end], "\r\n") {
				size += 1 + len(texts[end])
				end++
			}
		}
		text := strings.Join(texts[start:end], "\n")
		if len(text) > 500 {
			if firstErr == nil {
				firstErr = errors.New("aisub: subtitle exceeds the MyMemory query limit")
			}
			start = end
			continue
		}
		query := url.Values{"q": {text}, "langpair": {sourceLang + "|" + targetLang}}
		body, err := c.translateRequest(ctx, myMemoryProvider, http.MethodGet, "https://api.mymemory.translated.net/get?"+query.Encode(), nil)
		if err == nil {
			var reply string
			reply, err = parseMyMemoryTranslateReply(body)
			if err == nil {
				lines := translatedLines(reply, end-start)
				if lines == nil {
					err = errors.New("aisub: MyMemory changed subtitle line boundaries")
				} else {
					copy(out[start:end], lines)
				}
			}
		}
		if errors.Is(err, errTranslationCooling) {
			if firstErr != nil {
				return out, firstErr
			}
			return out, err
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
		start = end
	}
	return out, firstErr
}

func isMostlyChinese(s string) bool {
	han, letters := 0, 0
	for _, r := range s {
		if unicode.In(r, unicode.Hiragana, unicode.Katakana) {
			return false
		}
		if unicode.IsLetter(r) {
			letters++
			if unicode.Is(unicode.Han, r) {
				han++
			}
		}
	}
	return letters > 0 && han*2 >= letters
}

func parseClients5TranslateReply(body []byte, want int) ([]string, error) {
	var raw []any
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	if len(raw) != want {
		return nil, errors.New("aisub: clients5 reply count mismatch")
	}
	out := make([]string, want)
	for i, item := range raw {
		switch v := item.(type) {
		case string:
			out[i] = strings.TrimSpace(v)
		case []any:
			if len(v) > 0 {
				if s, ok := v[0].(string); ok {
					out[i] = strings.TrimSpace(s)
				}
			}
		}
		if out[i] == "" {
			return nil, errors.New("aisub: empty clients5 translation")
		}
	}
	return out, nil
}

func parseGoogleTranslateReply(body []byte) (string, error) {
	var raw []any
	if err := json.Unmarshal(body, &raw); err != nil || len(raw) == 0 {
		return "", errors.New("aisub: invalid google translate reply")
	}
	segs, ok := raw[0].([]any)
	if !ok {
		return "", errors.New("aisub: missing google translate segments")
	}
	var b strings.Builder
	for _, seg := range segs {
		arr, ok := seg.([]any)
		if !ok || len(arr) == 0 {
			continue
		}
		if s, ok := arr[0].(string); ok {
			b.WriteString(s)
		}
	}
	if b.Len() == 0 {
		return "", errors.New("aisub: empty google translate reply")
	}
	return b.String(), nil
}

func parseMyMemoryTranslateReply(body []byte) (string, error) {
	var resp struct {
		ResponseStatus int `json:"responseStatus"`
		ResponseData   struct {
			TranslatedText string `json:"translatedText"`
		} `json:"responseData"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", err
	}
	if resp.ResponseStatus != 200 || strings.TrimSpace(resp.ResponseData.TranslatedText) == "" {
		return "", fmt.Errorf("aisub: MyMemory status %d", resp.ResponseStatus)
	}
	return resp.ResponseData.TranslatedText, nil
}

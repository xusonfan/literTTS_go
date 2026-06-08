package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/yuin/goldmark"
	"golang.org/x/net/html"
)

// ============================================================
//  Microsoft Translator endpoint auth (ported from LibreTTS JS)
// ============================================================

const msEndpointURL = "https://dev.microsofttranslator.com/apps/endpoint?api-version=1.0"

const msSigningKey = "oik6PdDdMnOXemTbwvMn9de/h9lFnfBaCWbGMMZqqoSaQaqUOqjVGm5NqsmjcBI1x+sS9ugjB55HEJWRiFXYFw=="

type endpointCache struct {
	mu        sync.Mutex
	region    string
	token     string
	expiredAt int64
}

var epCache endpointCache

// refreshEndpoint ensures we have a valid Microsoft TTS endpoint token.
func refreshEndpoint() error {
	epCache.mu.Lock()
	defer epCache.mu.Unlock()

	now := time.Now().Unix()
	// Refresh if no token or expiring within 60 seconds
	if epCache.token == "" || now > epCache.expiredAt-60 {
		ep, err := getEndpoint()
		if err != nil {
			return fmt.Errorf("get endpoint: %w", err)
		}

		// Parse JWT payload to get expiry
		exp, err := parseJWTExp(ep.T)
		if err != nil {
			// Default expiry: 1 hour
			exp = now + 3600
		}

		epCache.region = ep.R
		epCache.token = ep.T
		epCache.expiredAt = exp
		log.Printf("获取 Endpoint, 过期时间剩余: %.2f 分钟", float64(exp-now)/60)
	}
	return nil
}

type endpointResponse struct {
	R string `json:"r"`
	T string `json:"t"`
}

func getEndpoint() (*endpointResponse, error) {
	sig, err := generateSignature(msEndpointURL)
	if err != nil {
		return nil, fmt.Errorf("generate signature: %w", err)
	}

	clientID := randomHex(16)

	req, err := http.NewRequest(http.MethodPost, msEndpointURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept-Language", "zh-Hans")
	req.Header.Set("X-ClientVersion", "4.0.530a 5fe1dc6c")
	req.Header.Set("X-UserId", "0f04d16a175c411e")
	req.Header.Set("X-HomeGeographicRegion", "zh-Hans-CN")
	req.Header.Set("X-ClientTraceId", clientID)
	req.Header.Set("X-MT-Signature", sig)
	req.Header.Set("User-Agent", "okhttp/4.5.0")
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Accept-Encoding", "gzip")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("endpoint request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("endpoint returned %d: %s", resp.StatusCode, string(body))
	}

	var ep endpointResponse
	if err := json.NewDecoder(resp.Body).Decode(&ep); err != nil {
		return nil, fmt.Errorf("decode endpoint: %w", err)
	}
	return &ep, nil
}

func generateSignature(endpointURL string) (string, error) {
	// Remove the "https://" prefix (same as JS: urlStr.split("://")[1])
	rawURL := endpointURL[strings.Index(endpointURL, "://")+3:]

	// URL-encode (same as JS encodeURIComponent)
	encodedURL := urlQueryEscape(rawURL)

	uuidStr := randomHex(16)
	formattedDate := formatDate()

	bytesToSign := strings.ToLower(fmt.Sprintf("MSTranslatorAndroidApp%s%s%s", encodedURL, formattedDate, uuidStr))

	key, err := base64.StdEncoding.DecodeString(msSigningKey)
	if err != nil {
		return "", fmt.Errorf("decode key: %w", err)
	}

	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(bytesToSign))
	signature := mac.Sum(nil)
	signatureBase64 := base64.StdEncoding.EncodeToString(signature)

	return fmt.Sprintf("MSTranslatorAndroidApp::%s::%s::%s", signatureBase64, formattedDate, uuidStr), nil
}

// urlQueryEscape mimics JS encodeURIComponent.
// Go's url.QueryEscape encodes spaces as +, but JS uses %20.
// For this specific URL there are no spaces, so it's fine.
func urlQueryEscape(s string) string {
	var buf bytes.Buffer
	for _, c := range []byte(s) {
		if isUnreserved(c) {
			buf.WriteByte(c)
		} else {
			buf.WriteString(fmt.Sprintf("%%%02X", c))
		}
	}
	return buf.String()
}

func isUnreserved(c byte) bool {
	return (c >= 'A' && c <= 'Z') ||
		(c >= 'a' && c <= 'z') ||
		(c >= '0' && c <= '9') ||
		c == '-' || c == '_' || c == '.' || c == '~' ||
		c == '!' || c == '*' || c == '\'' || c == '(' || c == ')'
}

func formatDate() string {
	// JavaScript toUTCString(): "Mon, 02 Jan 2006 15:04:05 GMT"
	// Then lowercase
	t := time.Now().UTC()
	return strings.ToLower(t.Format("Mon, 02 Jan 2006 15:04:05") + " GMT")
}

func parseJWTExp(token string) (int64, error) {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return 0, fmt.Errorf("invalid JWT")
	}
	payload := parts[1]
	decoded, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return 0, fmt.Errorf("decode JWT payload: %w", err)
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if err := json.Unmarshal(decoded, &claims); err != nil {
		return 0, fmt.Errorf("parse JWT claims: %w", err)
	}
	return claims.Exp, nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		// fallback — shouldn't happen
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// ============================================================
//  Markdown → plain text (using goldmark + html text extraction)
// ============================================================

var mdRenderer = goldmark.New()

func stripMarkdown(text string) string {
	if !containsMarkdown(text) {
		return text
	}

	var buf bytes.Buffer
	if err := mdRenderer.Convert([]byte(text), &buf); err != nil {
		return text
	}

	doc, err := html.Parse(strings.NewReader(buf.String()))
	if err != nil {
		return text
	}

	result := extractText(doc)

	// Fallback regex cleanup for markdown that CommonMark didn't parse
	// (e.g. **"text"**。 where **adjacent to punctuation)
	result = rxRemainingMD.ReplaceAllString(result, "$1")
	result = rxRemainingItalic.ReplaceAllString(result, "$1")
	result = rxRemainingStrikethrough.ReplaceAllString(result, "$1")

	return result
}

var (
	rxRemainingMD          = regexp.MustCompile(`\*\*(.+?)\*\*`)
	rxRemainingItalic      = regexp.MustCompile(`\*([^\*\n]+?)\*`)
	rxRemainingStrikethrough = regexp.MustCompile(`~~(.+?)~~`)
)

func containsMarkdown(s string) bool {
	markers := []string{"#", "*", "_", "`", "[", "<", "|", "~", "- ", ">", "1."}
	for _, m := range markers {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

func extractText(n *html.Node) string {
	var buf bytes.Buffer

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch n.Type {
		case html.TextNode:
			buf.WriteString(n.Data)

		case html.ElementNode:
			tag := n.Data
			switch tag {
			case "p", "h1", "h2", "h3", "h4", "h5", "h6", "li", "blockquote", "div":
				buf.WriteByte('\n')
			case "br":
				buf.WriteByte('\n')
			case "tr":
				buf.WriteByte('\n')
			case "td", "th":
				buf.WriteByte(' ')
			case "hr":
				buf.WriteString("\n---\n")
			case "img":
				for _, a := range n.Attr {
					if a.Key == "alt" {
						buf.WriteString(a.Val)
						break
					}
				}
			}

		case html.DocumentNode:
			// root node, just recurse into children
		}

		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}

		if n.Type == html.ElementNode && n.Data == "pre" {
			buf.WriteByte('\n')
		}
	}

	walk(n)

	result := buf.String()
	// Collapse multiple newlines
	result = strings.NewReplacer("\n\n\n", "\n\n", "\n\n\n", "\n\n").Replace(result)
	return strings.TrimSpace(result)
}

// ============================================================
//  SSML generation
// ============================================================

func generateSsml(text, voiceName string, rate, pitch int) string {
	// Escape XML special characters in text
	text = escapeXML(text)
	return fmt.Sprintf(`<speak xmlns="http://www.w3.org/2001/10/synthesis" xmlns:mstts="http://www.w3.org/2001/mstts" version="1.0" xml:lang="zh-CN">
  <voice name="%s">
    <mstts:express-as style="general" styledegree="1.0" role="default">
      <prosody rate="%d%%" pitch="%d%%" volume="50">%s</prosody>
    </mstts:express-as>
  </voice>
</speak>`, voiceName, rate, pitch, text)
}

func escapeXML(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	s = strings.ReplaceAll(s, "'", "&apos;")
	s = strings.ReplaceAll(s, `"`, "&quot;")
	return s
}

// ============================================================
//  TTS request to Azure (with long-text segmentation)
// ============================================================

const maxSegmentLen = 800  // safe limit per Azure TTS request
const maxConcurrency = 3   // max concurrent Azure TTS requests

// splitText splits text at sentence boundaries, each segment ≤ maxSegmentLen runes.
func splitText(text string) []string {
	runes := []rune(text)
	if len(runes) <= maxSegmentLen {
		return []string{text}
	}

	var segments []string
	start := 0
	for start < len(runes) {
		end := start + maxSegmentLen
		if end >= len(runes) {
			end = len(runes)
		} else {
			// look backwards for a sentence boundary
			boundaries := []rune{'。', '！', '？', '\n', '\r', '.', '!', '?', '；', ';'}
			cut := -1
			for i := end - 1; i >= start; i-- {
				for _, b := range boundaries {
					if runes[i] == b {
						cut = i + 1
						break
					}
				}
				if cut > 0 {
					break
				}
			}
			if cut > start {
				end = cut
			}
			// if no boundary found, just hard-cut at maxSegmentLen
		}
		segments = append(segments, string(runes[start:end]))
		start = end
	}
	return segments
}

func doTTS(text, voice string, rate, pitch int, format string, stripMD bool) ([]byte, string, error) {
	// Only strip Markdown when explicitly requested
	if stripMD {
		text = stripMarkdown(text)
	}

	segments := splitText(text)
	if len(segments) == 0 {
		return nil, "", fmt.Errorf("empty text after segmentation")
	}

	if format == "" {
		format = "audio-24khz-48kbitrate-mono-mp3"
	}

	// Ensure we have a valid endpoint token before fanning out
	if err := refreshEndpoint(); err != nil {
		return nil, "", fmt.Errorf("endpoint: %w", err)
	}

	type segmentResult struct {
		index int
		data  []byte
		err   error
	}

	results := make(chan segmentResult, len(segments))
	sem := make(chan struct{}, maxConcurrency)

	for i, seg := range segments {
		go func(idx int, segText string) {
			sem <- struct{}{}        // acquire
			defer func() { <-sem }() // release

			// Each goroutine re-reads region/token from cache
			epCache.mu.Lock()
			region := epCache.region
			token := epCache.token
			epCache.mu.Unlock()

			ssml := generateSsml(segText, voice, rate, pitch)
			url := fmt.Sprintf("https://%s.tts.speech.microsoft.com/cognitiveservices/v1", region)

			req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(ssml))
			if err != nil {
				results <- segmentResult{idx, nil, err}
				return
			}
			req.Header.Set("Authorization", token)
			req.Header.Set("Content-Type", "application/ssml+xml")
			req.Header.Set("X-Microsoft-OutputFormat", format)
			req.Header.Set("User-Agent", "okhttp/4.5.0")
			req.Header.Set("Origin", "https://azure.microsoft.com")
			req.Header.Set("Referer", "https://azure.microsoft.com/")

			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				results <- segmentResult{idx, nil, fmt.Errorf("azure tts segment %d: %w", idx, err)}
				return
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				body, _ := io.ReadAll(resp.Body)
				results <- segmentResult{idx, nil, fmt.Errorf("azure tts segment %d returned %d: %s", idx, resp.StatusCode, string(body))}
				return
			}

			audio, err := io.ReadAll(resp.Body)
			results <- segmentResult{idx, audio, err}
		}(i, seg)
	}

	// Collect results in order
	ordered := make([][]byte, len(segments))
	var contentType string
	for range segments {
		r := <-results
		if r.err != nil {
			return nil, "", r.err
		}
		ordered[r.index] = r.data
		if contentType == "" {
			contentType = "audio/mpeg"
		}
		if len(segments) > 1 {
			log.Printf("TTS segment %d/%d: %d bytes", r.index+1, len(segments), len(r.data))
		}
	}

	var audioBuf bytes.Buffer
	for _, data := range ordered {
		audioBuf.Write(data)
	}
	return audioBuf.Bytes(), contentType, nil
}

// ============================================================
//  Voice listing from Microsoft
// ============================================================

type msVoice struct {
	Name            string      `json:"Name"`
	ShortName       string      `json:"ShortName"`
	Gender          string      `json:"Gender"`
	Locale          string      `json:"Locale"`
	LocalName       string      `json:"LocalName"`
	WordsPerMinute  interface{} `json:"WordsPerMinute"`
	SampleRateHertz interface{} `json:"SampleRateHertz"`
}

func fetchVoices() ([]msVoice, error) {
	req, err := http.NewRequest(http.MethodGet, "https://eastus.api.speech.microsoft.com/cognitiveservices/voices/list", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")
	req.Header.Set("X-Ms-Useragent", "SpeechStudio/2021.05.001")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://azure.microsoft.com")
	req.Header.Set("Referer", "https://azure.microsoft.com")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("voices request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("voices returned %d: %s", resp.StatusCode, string(body))
	}

	var voices []msVoice
	if err := json.NewDecoder(resp.Body).Decode(&voices); err != nil {
		return nil, fmt.Errorf("decode voices: %w", err)
	}
	return voices, nil
}

// ============================================================
//  HTTP Handlers
// ============================================================

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, x-auth-token")
		w.Header().Set("Access-Control-Max-Age", "86400")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func ttsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	var (
		text   string
		voice  string
		rate   int
		pitch  int
		format string
		isPreview bool
		stripMD  bool
	)

	if r.Method == http.MethodPost {
		var body struct {
			Text    string `json:"text"`
			Voice   string `json:"voice"`
			Rate    *int   `json:"rate"`
			Pitch   *int   `json:"pitch"`
			Format  string `json:"format"`
			Preview *bool  `json:"preview"`
			StripMD *bool  `json:"strip_md"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusBadRequest)
			return
		}
		text = body.Text
		voice = body.Voice
		if body.Rate != nil {
			rate = *body.Rate
		}
		if body.Pitch != nil {
			pitch = *body.Pitch
		}
		format = body.Format
		if body.Preview != nil {
			isPreview = *body.Preview
		}
		if body.StripMD != nil {
			stripMD = *body.StripMD
			log.Printf("POST strip_md=%v", stripMD)
		}
	} else if r.Method == http.MethodGet {
		q := r.URL.Query()
		text = q.Get("t")
		voice = q.Get("v")
		fmt.Sscanf(q.Get("r"), "%d", &rate)
		fmt.Sscanf(q.Get("p"), "%d", &pitch)
		format = q.Get("o")
		isPreview = q.Get("d") == "true"
		stripMD = q.Get("strip_md") == "true"
	} else {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	if text == "" {
		http.Error(w, `{"error":"text is required"}`, http.StatusBadRequest)
		return
	}
	if voice == "" {
		voice = "zh-CN-XiaoxiaoMultilingualNeural"
	}

	// Preview: only first 20 characters
	ttsText := text
	if isPreview && len([]rune(text)) > 20 {
		ttsText = string([]rune(text)[:20])
	}

	log.Printf("doTTS strip_md=%v text=%d chars", stripMD, len([]rune(ttsText)))
	audio, contentType, err := doTTS(ttsText, voice, rate, pitch, format, stripMD)
	if err != nil {
		log.Printf("TTS error: %v", err)
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", contentType)
	if isPreview {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.mp3"`, voice))
	}
	w.Write(audio)
}

func voicesHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	q := r.URL.Query()
	localeFilter := strings.ToLower(q.Get("l"))
	format := q.Get("f")

	voices, err := fetchVoices()
	if err != nil {
		log.Printf("Voices error: %v", err)
		http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusInternalServerError)
		return
	}

	if localeFilter != "" {
		var filtered []msVoice
		for _, v := range voices {
			if strings.Contains(strings.ToLower(v.Locale), localeFilter) {
				filtered = append(filtered, v)
			}
		}
		voices = filtered
	}

	switch format {
	case "0":
		// TTS-Server format (plain text)
		var buf bytes.Buffer
		for _, v := range voices {
			gender := "0" // Female
			if v.Gender == "Male" {
				gender = "1"
			}
			wpm := ""
			if v.WordsPerMinute != nil {
				wpm = fmt.Sprintf("%v", v.WordsPerMinute)
			}
			sr := "24000"
			if v.SampleRateHertz != nil {
				sr = fmt.Sprintf("%v", v.SampleRateHertz)
			}
			buf.WriteString(fmt.Sprintf(`
- !!org.nobody.multitts.tts.speaker.Speaker
  avatar: ''
  code: %s
  desc: ''
  extendUI: ''
  gender: %s
  name: %s
  note: 'wpm: %s'
  param: ''
  sampleRate: %s
  speed: 1.5
  type: 1
  volume: 1`, v.ShortName, gender, v.LocalName, wpm, sr))
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write(buf.Bytes())

	case "1":
		// Simple map: ShortName -> LocalName
		m := make(map[string]string)
		for _, v := range voices {
			m[v.ShortName] = v.LocalName
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		json.NewEncoder(w).Encode(m)

	default:
		// Full JSON
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		json.NewEncoder(w).Encode(voices)
	}
}

func checkPasswordHandler(w http.ResponseWriter, r *http.Request) {
	pass := os.Getenv("PASSWORD")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]bool{"requirePassword": pass != ""})
}

func verifyPasswordHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid request"}`, http.StatusBadRequest)
		return
	}
	envPass := os.Getenv("PASSWORD")
	if envPass != "" && body.Password == envPass {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]bool{"valid": true})
	} else {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"valid": false, "error": "Invalid password",
		})
	}
}

// ============================================================
//  Main entry point
// ============================================================

func main() {
	port := flag.Int("port", 8080, "HTTP server port")
	addr := flag.String("addr", "127.0.0.1", "bind address")
	flag.Parse()

	mux := http.NewServeMux()

	// API routes
	mux.HandleFunc("/api/tts", ttsHandler)
	mux.HandleFunc("/api/voices", voicesHandler)
	mux.HandleFunc("/api/check-password", checkPasswordHandler)
	mux.HandleFunc("/api/verify-password", verifyPasswordHandler)

	// Static file server for web frontend
	mux.Handle("/", http.FileServer(http.Dir("web")))

	server := &http.Server{
		Addr:    fmt.Sprintf("%s:%d", *addr, *port),
		Handler: corsMiddleware(mux),
	}

	// Graceful shutdown
	go func() {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		<-sigCh
		log.Println("Shutting down...")
		server.Close()
	}()

	// Sanity check: pre-populate endpoint cache
	if err := refreshEndpoint(); err != nil {
		log.Printf("警告: 无法获取 TTS 端点: %v (将按需重试)", err)
	} else {
		log.Println("TTS 端点获取成功")
	}

	// Estimate max voices from locale
	log.Printf("LibreTTS 本地版启动: http://%s:%d", *addr, *port)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("Server error: %v", err)
	}
}
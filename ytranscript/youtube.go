// Package ytranscript fetches YouTube video transcripts via the internal Innertube API.
// No API key or headless browser required.
package ytranscript

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
)

const (
	userAgent    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
	watchURL     = "https://www.youtube.com/watch?v=%s"
	innertubeURL = "https://www.youtube.com/youtubei/v1/player?key=%s"
)

// ErrBlocked is returned when YouTube blocks the request (IP rate-limit or bot detection).
var ErrBlocked = fmt.Errorf("request blocked by YouTube (IP rate-limited or bot-detected)")

var videoIDRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{11}$`)

// ParseVideoID extracts a video ID from a YouTube URL or returns the input as-is
// if it already looks like a video ID. Handles watch, short, embed, and shorts URLs.
func ParseVideoID(input string) (string, error) {
	// bare ID
	if videoIDRe.MatchString(input) {
		return input, nil
	}

	u, err := url.Parse(input)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid video ID or URL: %q", input)
	}

	// youtu.be/<id>
	if strings.HasSuffix(u.Host, "youtu.be") {
		id := strings.TrimPrefix(u.Path, "/")
		if videoIDRe.MatchString(id) {
			return id, nil
		}
	}

	// youtube.com/watch?v=<id>
	if id := u.Query().Get("v"); videoIDRe.MatchString(id) {
		return id, nil
	}

	// youtube.com/embed/<id>, /shorts/<id>, /live/<id>
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	if len(parts) >= 2 {
		id := parts[1]
		if videoIDRe.MatchString(id) {
			return id, nil
		}
	}

	return "", fmt.Errorf("could not extract video ID from %q", input)
}

// Snippet is a single timed caption entry.
type Snippet struct {
	Text     string  `json:"text"`
	Start    float64 `json:"start"`
	Duration float64 `json:"duration"`
}

// Transcript holds all snippets for a video in a given language.
type Transcript struct {
	VideoID      string
	Language     string
	LanguageCode string
	IsGenerated  bool
	Snippets     []Snippet
}

// Text returns the full transcript as a single string.
func (t *Transcript) Text() string {
	parts := make([]string, len(t.Snippets))
	for i, s := range t.Snippets {
		parts[i] = s.Text
	}
	return strings.Join(parts, " ")
}

// Language describes an available caption language for a video.
// IsTranslation is true for languages available via YouTube's translation feature,
// as opposed to natively uploaded caption tracks.
type Language struct {
	Code          string
	Name          string
	IsGenerated   bool
	IsTranslation bool
}

// Session holds fetched player metadata for a video, allowing language listing
// and transcript fetching without redundant HTTP requests.
type Session struct {
	VideoID      string
	tracks       []captionTrack
	translations []translationLanguage
	client       *http.Client
}

// NewSession fetches player metadata for the given video ID.
func NewSession(videoID string) (*Session, error) {
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}

	playerJSON, err := fetchPlayerJSON(c, videoID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch player data: %w", err)
	}

	slog.Debug("fetched player data", "videoID", videoID, "size", len(playerJSON))

	tracks, err := extractCaptionTracks(playerJSON)
	if err != nil {
		return nil, fmt.Errorf("failed to extract caption tracks: %w", err)
	}

	translations := extractTranslationLanguages(playerJSON)

	return &Session{VideoID: videoID, tracks: tracks, translations: translations, client: c}, nil
}

// Languages returns all available caption languages for the video,
// including languages available via translation.
func (s *Session) Languages() []Language {
	langs := make([]Language, 0, len(s.tracks)+len(s.translations))
	for _, t := range s.tracks {
		langs = append(langs, Language{
			Code:        t.LanguageCode,
			Name:        t.nameText(),
			IsGenerated: t.Kind == "asr",
		})
	}
	for _, tl := range s.translations {
		langs = append(langs, Language{
			Code:          tl.LanguageCode,
			Name:          tl.Name,
			IsTranslation: true,
		})
	}
	return langs
}

// Fetch retrieves the transcript for the given language code.
// If the code matches a translation language, it fetches via YouTube's translation feature.
// Returns an error if no matching track or translation is found.
func (s *Session) Fetch(langCode string) (*Transcript, error) {
	track := selectTrack(s.tracks, langCode)
	if track != nil {
		return s.fetchFromTrack(track, track.nameText(), langCode, track.Kind == "asr")
	}

	// check if it's a translation language
	var translationName string
	for _, tl := range s.translations {
		if tl.LanguageCode == langCode {
			translationName = tl.Name
			break
		}
	}
	if translationName == "" {
		return nil, fmt.Errorf("no caption track found for language %q", langCode)
	}

	// find a translatable native track to base the translation on
	translatableTrack := selectTranslatableTrack(s.tracks)
	if translatableTrack == nil {
		return nil, fmt.Errorf("no translatable track available for video %s", s.VideoID)
	}

	return s.fetchFromTrack(translatableTrack, translationName, langCode, false)
}

func (s *Session) fetchFromTrack(track *captionTrack, langName, langCode string, isGenerated bool) (*Transcript, error) {
	url := track.BaseURL
	if langCode != track.LanguageCode {
		url += "&tlang=" + langCode
	}

	snippets, err := fetchSnippets(s.client, url)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch caption snippets: %w", err)
	}

	return &Transcript{
		VideoID:      s.VideoID,
		Language:     langName,
		LanguageCode: langCode,
		IsGenerated:  isGenerated,
		Snippets:     snippets,
	}, nil
}

// --- internal types ---

type captionTrack struct {
	BaseURL        string `json:"baseUrl"`
	LanguageCode   string `json:"languageCode"`
	Kind           string `json:"kind"` // "asr" = auto-generated
	IsTranslatable bool   `json:"isTranslatable"`
	Name           struct {
		SimpleText string `json:"simpleText"`
		Runs       []struct {
			Text string `json:"text"`
		} `json:"runs"`
	} `json:"name"`
}

type translationLanguage struct {
	LanguageCode string `json:"languageCode"`
	LanguageName struct {
		Runs []struct {
			Text string `json:"text"`
		} `json:"runs"`
	} `json:"languageName"`
	Name string // resolved from LanguageName after parsing
}

func (c *captionTrack) nameText() string {
	if c.Name.SimpleText != "" {
		return c.Name.SimpleText
	}
	if len(c.Name.Runs) > 0 {
		return c.Name.Runs[0].Text
	}
	return ""
}

type playerResponse struct {
	Captions struct {
		PlayerCaptionsTracklistRenderer struct {
			CaptionTracks      []captionTrack        `json:"captionTracks"`
			TranslationLanguages []translationLanguage `json:"translationLanguages"`
		} `json:"playerCaptionsTracklistRenderer"`
	} `json:"captions"`
}

var innertubeAPIKeyRe = regexp.MustCompile(`"INNERTUBE_API_KEY":\s*"([a-zA-Z0-9_-]+)"`)

func fetchAPIKey(client *http.Client, videoID string) (string, error) {
	req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf(watchURL, videoID), nil)
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Language", "en-US")

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetching watch page: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	m := innertubeAPIKeyRe.FindSubmatch(data)
	if m == nil {
		return "", fmt.Errorf("INNERTUBE_API_KEY not found in watch page")
	}
	return string(m[1]), nil
}

func fetchPlayerJSON(client *http.Client, videoID string) ([]byte, error) {
	apiKey, err := fetchAPIKey(client, videoID)
	if err != nil {
		return nil, fmt.Errorf("fetching API key: %w", err)
	}

	body, _ := json.Marshal(map[string]any{
		"videoId": videoID,
		"context": map[string]any{
			"client": map[string]any{
				"clientName":    "ANDROID",
				"clientVersion": "20.10.38",
			},
		},
	})

	req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf(innertubeURL, apiKey), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("innertube request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("innertube returned %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

func extractCaptionTracks(data []byte) ([]captionTrack, error) {
	var pr playerResponse
	if err := json.Unmarshal(data, &pr); err != nil {
		return nil, fmt.Errorf("parsing player response: %w", err)
	}
	tracks := pr.Captions.PlayerCaptionsTracklistRenderer.CaptionTracks
	if len(tracks) == 0 {
		return nil, fmt.Errorf("no caption tracks found (captions may be disabled)")
	}
	return tracks, nil
}

func extractTranslationLanguages(data []byte) []translationLanguage {
	var pr playerResponse
	if err := json.Unmarshal(data, &pr); err != nil {
		return nil
	}
	raw := pr.Captions.PlayerCaptionsTracklistRenderer.TranslationLanguages
	for i := range raw {
		if len(raw[i].LanguageName.Runs) > 0 {
			raw[i].Name = raw[i].LanguageName.Runs[0].Text
		}
	}
	return raw
}

// selectTranslatableTrack returns the first track that supports translation.
func selectTranslatableTrack(tracks []captionTrack) *captionTrack {
	for i := range tracks {
		if tracks[i].IsTranslatable {
			return &tracks[i]
		}
	}
	return nil
}

// selectTrack returns the track matching langCode, preferring manual over auto-generated.
// Returns nil if no match is found.
func selectTrack(tracks []captionTrack, langCode string) *captionTrack {
	// manual match first
	for i := range tracks {
		if tracks[i].LanguageCode == langCode && tracks[i].Kind != "asr" {
			return &tracks[i]
		}
	}
	// then auto-generated
	for i := range tracks {
		if tracks[i].LanguageCode == langCode {
			return &tracks[i]
		}
	}
	return nil
}

// --- caption XML parsing ---

type xmlTranscript struct {
	Texts []struct {
		Text  string  `xml:",chardata"`
		Start float64 `xml:"start,attr"`
		Dur   float64 `xml:"dur,attr"`
	} `xml:"text"`
}

func fetchSnippets(client *http.Client, baseURL string) ([]Snippet, error) {
	baseURL = strings.ReplaceAll(baseURL, "&fmt=srv3", "")
	req, _ := http.NewRequest(http.MethodGet, baseURL, nil)
	req.Header.Set("User-Agent", userAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching captions: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	if strings.HasPrefix(string(data), "<html") {
		return nil, ErrBlocked
	}

	var xt xmlTranscript
	if err := xml.Unmarshal(data, &xt); err != nil {
		return nil, fmt.Errorf("parsing caption XML: %w", err)
	}

	snippets := make([]Snippet, 0, len(xt.Texts))
	for _, t := range xt.Texts {
		if t.Text == "" {
			continue
		}
		snippets = append(snippets, Snippet{
			Text:     cleanText(t.Text),
			Start:    t.Start,
			Duration: t.Dur,
		})
	}
	return snippets, nil
}

// cleanText decodes HTML entities left after XML parsing.
func cleanText(s string) string {
	s = strings.ReplaceAll(s, "&amp;", "&")
	s = strings.ReplaceAll(s, "&lt;", "<")
	s = strings.ReplaceAll(s, "&gt;", ">")
	s = strings.ReplaceAll(s, "&quot;", `"`)
	s = strings.ReplaceAll(s, "&#39;", "'")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

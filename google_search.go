package main

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

var GoogleSearchDefinition = ToolDefinition{
	Name: "google_search",
	Description: `Search Google for a query and return a list of result URLs plus Google's AI Overview (best-effort).

Open the returned URLs with the fetch_url tool to read their contents.

If GOOGLE_API_KEY and GOOGLE_CX are set (in .env), the official Google Custom
Search JSON API is used (reliable). Otherwise the tool scrapes the Google HTML
search page; if Google blocks it, DuckDuckGo is used as a fallback.`,
	InputSchema: GoogleSearchInputSchema,
	Function:    GoogleSearch,
}

type GoogleSearchInput struct {
	Query string `json:"query" jsonschema_description:"The search query text"`
	Num   int    `json:"num,omitempty" jsonschema_description:"Optional number of results to return (1-20). Defaults to 10."`
}

var GoogleSearchInputSchema = GenerateSchema[GoogleSearchInput]()

const (
	googleSearchTimeout  = 20 * time.Second
	googleSearchUA       = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
	googleSearchMaxNum   = 20
	googleSearchMaxBody  = 2000000 // bytes of the search page to read
	googleOverviewLimit  = 1800    // max runes of the AI overview text
	googleOverviewWindow = 30000   // bytes after the "AI Overview" marker to inspect
)

func GoogleSearch(input json.RawMessage) (string, error) {
	searchInput := GoogleSearchInput{}
	err := json.Unmarshal(input, &searchInput)
	if err != nil {
		return "", fmt.Errorf("invalid tool input: %w", err)
	}
	if strings.TrimSpace(searchInput.Query) == "" {
		return "", fmt.Errorf("query is required")
	}

	num := searchInput.Num
	if num <= 0 {
		num = 10
	}
	if num > googleSearchMaxNum {
		num = googleSearchMaxNum
	}

	if key := os.Getenv("GOOGLE_API_KEY"); key != "" {
		return googleSearchAPI(key, os.Getenv("GOOGLE_CX"), searchInput.Query, num)
	}

	result, err := googleSearchHTML(searchInput.Query, num)
	if err == nil {
		return result, nil
	}
	// google is unreachable or blocked; try duckduckgo as a fallback
	return duckduckgoSearch(searchInput.Query, num)
}

// googleSearchAPI queries the official Google Custom Search JSON API.
func googleSearchAPI(key, cx, query string, num int) (string, error) {
	if cx == "" {
		return "", fmt.Errorf("GOOGLE_API_KEY is set but GOOGLE_CX is missing; add both to .env")
	}

	endpoint := "https://www.googleapis.com/customsearch/v1?" + url.Values{
		"key": {key},
		"cx":  {cx},
		"q":   {query},
		"num": {fmt.Sprint(num)},
	}.Encode()

	ctx, cancel := context.WithTimeout(context.Background(), googleSearchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("User-Agent", googleSearchUA)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to fetch url: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("failed to read response body: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		var apiErr struct {
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(body, &apiErr) == nil && apiErr.Error != nil && apiErr.Error.Message != "" {
			return "", fmt.Errorf("google custom search api error: %s", apiErr.Error.Message)
		}
		return "", fmt.Errorf("google custom search api returned status %s", resp.Status)
	}

	var results struct {
		Items []struct {
			Title   string `json:"title"`
			Link    string `json:"link"`
			Snippet string `json:"snippet"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &results); err != nil {
		return "", fmt.Errorf("failed to parse google response: %w", err)
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "query: %s\nsource: google custom search api\n", query)
	if len(results.Items) == 0 {
		sb.WriteString("\nno results found\n")
		return sb.String(), nil
	}
	sb.WriteString("\n=== results ===\n")
	for i, item := range results.Items {
		fmt.Fprintf(&sb, "%d. %s\n   %s\n", i+1, item.Link, strings.TrimSpace(item.Title))
		if snippet := strings.TrimSpace(item.Snippet); snippet != "" {
			fmt.Fprintf(&sb, "   %s\n", snippet)
		}
	}
	return sb.String(), nil
}

// googleSearchHTML scrapes the Google HTML search page.
func googleSearchHTML(query string, num int) (string, error) {
	pageURL := "https://www.google.com/search?" + url.Values{
		"q":   {query},
		"num": {fmt.Sprint(num)},
		"hl":  {"en"},
	}.Encode()

	page, status, err := fetchPage(pageURL)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK ||
		strings.Contains(page, "detected unusual traffic") ||
		strings.Contains(page, "/sorry/index") {
		return "", fmt.Errorf("google blocked this request (status %d)", status)
	}

	aiOverview := extractGoogleAIOverview(page)
	urls := extractGoogleResultURLs(page, num)

	if len(urls) == 0 && aiOverview == "" {
		// google served a js-only page without parseable links; use the fallback
		return duckduckgoSearch(query, num)
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "query: %s\nsource: google html\n", query)

	if aiOverview != "" {
		sb.WriteString("\n=== google AI overview (best-effort extraction) ===\n")
		sb.WriteString(aiOverview)
		sb.WriteString("\n")
	}

	if len(urls) == 0 {
		sb.WriteString("\nno result links parsed (google layout may have changed)\n")
		return sb.String(), nil
	}

	sb.WriteString("\n=== results ===\n")
	for i, link := range urls {
		fmt.Fprintf(&sb, "%d. %s\n", i+1, link)
	}
	sb.WriteString("\nnote: open these urls with the fetch_url tool to read their contents\n")
	return sb.String(), nil
}

// fetchPage performs a plain GET request and returns the body and the HTTP status code.
func fetchPage(pageURL string) (string, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), googleSearchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return "", 0, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("User-Agent", googleSearchUA)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("failed to fetch url: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, googleSearchMaxBody))
	if err != nil {
		return "", resp.StatusCode, fmt.Errorf("failed to read response body: %w", err)
	}
	return string(body), resp.StatusCode, nil
}

// duckduckgoSearch is the fallback for when Google blocks scraping: the
// DuckDuckGo HTML endpoint serves plain, easy-to-parse result pages.
func duckduckgoSearch(query string, num int) (string, error) {
	pageURL := "https://html.duckduckgo.com/html/?" + url.Values{
		"q": {query},
	}.Encode()

	page, status, err := fetchPage(pageURL)
	if err != nil {
		return "", fmt.Errorf("google scrape failed and duckduckgo is unreachable: %w", err)
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("google scrape failed and duckduckgo returned status %d", status)
	}

	urls := extractGoogleResultURLs(page, num)
	if len(urls) == 0 {
		return "", fmt.Errorf("no result links from google or duckduckgo")
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "query: %s\nsource: duckduckgo (google was blocked or returned no links)\n", query)
	sb.WriteString("\n=== results ===\n")
	for i, link := range urls {
		fmt.Fprintf(&sb, "%d. %s\n", i+1, link)
	}
	sb.WriteString("\nnote: open these urls with the fetch_url tool to read their contents\n")
	return sb.String(), nil
}

var (
	googleAnchorRe      = regexp.MustCompile(`(?i)<a\b[^>]*\bhref="([^"]*)"`)
	googleScriptStyleRe = regexp.MustCompile(`(?is)<(script|style|noscript|svg)\b[^>]*>.*?</(script|style|noscript|svg)>`)
	googleTagRe         = regexp.MustCompile(`(?s)<[^>]+>`)
	googleWhitespaceRe  = regexp.MustCompile(`\s+`)
)

// extractGoogleResultURLs pulls external result links out of the search page.
func extractGoogleResultURLs(page string, num int) []string {
	matches := googleAnchorRe.FindAllStringSubmatch(page, -1)

	seen := map[string]bool{}
	var urls []string
	for _, match := range matches {
		if len(urls) >= num {
			break
		}
		link := normalizeGoogleLink(match[1])
		if link == "" || seen[link] {
			continue
		}
		seen[link] = true
		urls = append(urls, link)
	}
	return urls
}

// normalizeGoogleLink cleans up one href value and drops google-internal links.
func normalizeGoogleLink(raw string) string {
	raw = html.UnescapeString(raw)
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw // scheme-relative link, e.g. //duckduckgo.com/l/?uddg=...
	}
	if strings.HasPrefix(raw, "/url?") {
		if u, err := url.Parse(raw); err == nil {
			if q := u.Query().Get("q"); q != "" {
				raw = q
			}
		}
	}

	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}

	host := strings.ToLower(u.Host)

	// follow search-engine redirect links: google /url?q=... and ddg /l/?uddg=...
	if isGoogleHost(host) && u.Path == "/url" {
		target := u.Query().Get("q")
		if target == "" {
			return ""
		}
		u2, err := url.Parse(target)
		if err != nil || (u2.Scheme != "http" && u2.Scheme != "https") || u2.Host == "" {
			return ""
		}
		u, host = u2, strings.ToLower(u2.Host)
	}
	if isDDGHost(host) && (u.Path == "/l" || u.Path == "/l/") {
		target := u.Query().Get("uddg")
		if target == "" {
			return ""
		}
		u2, err := url.Parse(target)
		if err != nil || (u2.Scheme != "http" && u2.Scheme != "https") || u2.Host == "" {
			return ""
		}
		u, host = u2, strings.ToLower(u2.Host)
	}

	if isGoogleInternalHost(host) || isDDGHost(host) {
		return ""
	}

	u.Fragment = ""
	u.RawFragment = ""
	return u.String()
}

func isGoogleInternalHost(host string) bool {
	if strings.HasPrefix(host, "google.") || strings.HasPrefix(host, "www.google.") {
		return true // google.com and ccTLDs: google.ru, google.de, ...
	}
	for _, suffix := range []string{
		".google.com",
		".gstatic.com",
		".googleusercontent.com",
		".googleapis.com",
		".googlevideo.com",
		".googleadservices.com",
		".googlesyndication.com",
		".doubleclick.net",
	} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

func isGoogleHost(host string) bool {
	return host == "google.com" || strings.HasSuffix(host, ".google.com") ||
		strings.HasPrefix(host, "google.") || strings.HasPrefix(host, "www.google.")
}

func isDDGHost(host string) bool {
	return host == "duckduckgo.com" || strings.HasSuffix(host, ".duckduckgo.com")
}

// extractGoogleAIOverview looks for an "AI Overview" heading and converts the
// markup that follows it to plain text. Google renders the overview with
// JavaScript, so this works only when the text is present in the raw HTML.
func extractGoogleAIOverview(page string) string {
	cleaned := googleScriptStyleRe.ReplaceAllString(page, " ")

	for _, marker := range []string{"AI Overview", "AI overview", "Обзор ИИ"} {
		idx := strings.Index(cleaned, marker)
		if idx < 0 {
			continue
		}
		end := idx + googleOverviewWindow
		if end > len(cleaned) {
			end = len(cleaned)
		}

		text := htmlToText(cleaned[idx:end])
		text = strings.TrimSpace(strings.TrimPrefix(text, marker))
		if text == "" {
			continue
		}
		if utf8.RuneCountInString(text) > googleOverviewLimit {
			runes := []rune(text)
			text = string(runes[:googleOverviewLimit]) + "..."
		}
		return text
	}
	return ""
}

func htmlToText(s string) string {
	text := googleTagRe.ReplaceAllString(s, " ")
	text = html.UnescapeString(text)
	text = googleWhitespaceRe.ReplaceAllString(text, " ")
	return strings.TrimSpace(text)
}

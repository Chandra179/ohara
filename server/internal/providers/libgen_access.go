package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	htmlnode "golang.org/x/net/html"

	"github.com/Chandra179/trafae/server/internal/books"
)

const (
	libgenUserAgent  = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36 Trafae/1.0"
	libgenSearchRows = 25
	maxISBNQueries   = 3
)

var (
	libgenMD5Pattern  = regexp.MustCompile(`(?i)^[a-f0-9]{32}$`)
	libgenISBNPattern = regexp.MustCompile(`(?i)(?:97[89][0-9Xx-]{10,16}|[0-9Xx-]{10,13})`)
)

type libgenEditionField struct {
	Name  string `json:"name_en"`
	Value string `json:"value"`
}

type libgenAccessProvider struct {
	client  *http.Client
	baseURL *url.URL
}

type libgenSearchRow struct {
	id       string
	md5      string
	title    string
	author   string
	pubYear  string
	language string
	size     string
	ext      string
}

type libgenFileRecord struct {
	MD5       string `json:"md5"`
	Filesize  string `json:"filesize"`
	Extension string `json:"extension"`
	Editions  map[string]struct {
		EditionID string `json:"e_id"`
	} `json:"editions"`
}

type libgenEditionRecord struct {
	Title     string                        `json:"title"`
	Author    string                        `json:"author"`
	Year      string                        `json:"year"`
	Pages     string                        `json:"pages"`
	Publisher string                        `json:"publisher"`
	Add       map[string]libgenEditionField `json:"add"`
}

func NewLibgenAccessProvider(client *http.Client, baseURL string) books.AccessOptionsProvider {
	if client == nil {
		client = &http.Client{}
	}
	parsed, err := url.Parse(strings.TrimRight(strings.TrimSpace(baseURL), "/"))
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Port() != "" ||
		parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" || !isLibgenMirrorHost(parsed.Hostname()) {
		parsed, _ = url.Parse("https://libgen.li")
	}
	return &libgenAccessProvider{client: client, baseURL: parsed}
}

func isLibgenMirrorHost(host string) bool {
	switch strings.ToLower(host) {
	case "libgen.li", "libgen.vg", "libgen.la", "libgen.bz", "libgen.gl":
		return true
	default:
		return false
	}
}

func (p *libgenAccessProvider) FindAccessOptions(ctx context.Context, request books.AccessOptionsRequest) ([]books.AccessOption, error) {
	title := strings.TrimSpace(request.Title)
	if title == "" {
		return nil, errors.New("title is required")
	}
	inputISBNs := normalizedISBNs(request.ISBNs)
	var exactOptions []books.AccessOption
	for _, isbn := range inputISBNs[:min(len(inputISBNs), maxISBNQueries)] {
		rows, err := p.search(ctx, isbn)
		if err != nil {
			return nil, err
		}
		options, err := p.enrichRows(ctx, rows)
		if err != nil {
			return nil, err
		}
		for _, option := range options {
			if intersectsISBNs(inputISBNs, normalizedISBNs(option.ISBNs)) {
				option.MatchType = "isbn"
				exactOptions = append(exactOptions, option)
			}
		}
	}
	if len(exactOptions) > 0 {
		return rankLibgenOptions(mergeLibgenOptions(exactOptions), request), nil
	}

	query := strings.TrimSpace(title + " " + strings.Join(request.Authors, " "))
	rows, err := p.search(ctx, query)
	if err != nil {
		return nil, err
	}
	options, err := p.enrichRows(ctx, rows)
	if err != nil {
		return nil, err
	}
	for i := range options {
		if len(request.Authors) == 0 {
			options[i].MatchType = "title"
		} else {
			options[i].MatchType = "title_author"
		}
	}
	return rankLibgenOptions(options, request), nil
}

func mergeLibgenOptions(options []books.AccessOption) []books.AccessOption {
	seen := make(map[string]struct{}, len(options))
	merged := make([]books.AccessOption, 0, len(options))
	for _, option := range options {
		key := strings.ToLower(option.Provider + "|" + option.Format + "|" + option.URL)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		merged = append(merged, option)
	}
	return merged
}

func (p *libgenAccessProvider) search(ctx context.Context, query string) ([]libgenSearchRow, error) {
	searchURL := *p.baseURL
	searchURL.Path = "/index.php"
	searchURL.RawQuery = url.Values{"req": []string{query}, "res": []string{strconv.Itoa(libgenSearchRows)}}.Encode()
	body, err := p.fetch(ctx, searchURL.String(), "text/html")
	if err != nil {
		return nil, err
	}
	if bytes.Contains(bytes.ToLower(body), []byte("welcome to nginx")) {
		return nil, errors.New("mirror returned a placeholder page")
	}
	return parseLibgenSearchRows(body), nil
}

func (p *libgenAccessProvider) enrichRows(ctx context.Context, rows []libgenSearchRow) ([]books.AccessOption, error) {
	if len(rows) == 0 {
		return []books.AccessOption{}, nil
	}
	ids := make([]string, 0, len(rows))
	seenIDs := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		if _, exists := seenIDs[row.id]; exists {
			continue
		}
		ids = append(ids, row.id)
		seenIDs[row.id] = struct{}{}
	}

	fileRecords, err := p.fetchJSONMap(ctx, url.Values{
		"object": []string{"f"}, "ids": []string{strings.Join(ids, ",")}, "addkeys": []string{"*"},
	})
	if err != nil {
		return nil, err
	}
	fileByID := make(map[string]libgenFileRecord, len(fileRecords))
	editionIDs := make([]string, 0, len(rows))
	seenEditions := make(map[string]struct{}, len(rows))
	for id, raw := range fileRecords {
		var record libgenFileRecord
		if err := json.Unmarshal(raw, &record); err != nil {
			return nil, fmt.Errorf("parse file metadata: %w", err)
		}
		fileByID[id] = record
		for _, edition := range record.Editions {
			if edition.EditionID == "" {
				continue
			}
			if _, exists := seenEditions[edition.EditionID]; exists {
				continue
			}
			editionIDs = append(editionIDs, edition.EditionID)
			seenEditions[edition.EditionID] = struct{}{}
		}
	}

	editionByID := map[string]libgenEditionRecord{}
	if len(editionIDs) > 0 {
		editions, err := p.fetchJSONMap(ctx, url.Values{
			"object": []string{"e"}, "ids": []string{strings.Join(editionIDs, ",")}, "addkeys": []string{"*"},
		})
		if err != nil {
			// The result table already includes enough metadata to present a
			// candidate, but without edition metadata it cannot be marked as an
			// exact ISBN match. Continue with the visible table values.
			return p.optionsFromRows(rows, fileByID, editionByID), nil
		}
		for id, raw := range editions {
			var record libgenEditionRecord
			if err := json.Unmarshal(raw, &record); err != nil {
				continue
			}
			editionByID[id] = record
		}
	}
	return p.optionsFromRows(rows, fileByID, editionByID), nil
}

func (p *libgenAccessProvider) optionsFromRows(rows []libgenSearchRow, files map[string]libgenFileRecord, editions map[string]libgenEditionRecord) []books.AccessOption {
	options := make([]books.AccessOption, 0, len(rows))
	for _, row := range rows {
		file := files[row.id]
		extension := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(firstNonEmpty(file.Extension, row.ext)), "."))
		if extension != "pdf" && extension != "epub" {
			continue
		}
		md5 := strings.ToLower(firstNonEmpty(file.MD5, row.md5))
		if !libgenMD5Pattern.MatchString(md5) {
			continue
		}
		title, author, year, language := row.title, row.author, row.pubYear, row.language
		var isbns []string
		for _, ref := range file.Editions {
			if edition, ok := editions[ref.EditionID]; ok {
				title = firstNonEmpty(edition.Title, title)
				author = firstNonEmpty(edition.Author, author)
				year = firstNonEmpty(edition.Year, year)
				isbns = append(isbns, extractEditionISBNs(edition.Add)...)
				for _, field := range edition.Add {
					if strings.EqualFold(strings.TrimSpace(field.Name), "language") {
						language = firstNonEmpty(field.Value, language)
					}
				}
				break
			}
		}
		if title == "" {
			continue
		}
		base := *p.baseURL
		base.Path = "/ads.php"
		base.RawQuery = url.Values{"md5": []string{md5}}.Encode()
		options = append(options, books.AccessOption{
			Provider: "libgen", Format: extension, URL: base.String(),
			Title: title, Authors: splitAuthors(author), Year: parseYearString(year),
			Language: language, SizeBytes: parseLibgenSize(firstNonEmpty(file.Filesize, row.size)),
			ISBNs: normalizedDisplayISBNs(isbns), RightsStatus: "unverified",
		})
	}
	return options
}

func (p *libgenAccessProvider) fetchJSONMap(ctx context.Context, query url.Values) (map[string]json.RawMessage, error) {
	endpoint := *p.baseURL
	endpoint.Path = "/json.php"
	endpoint.RawQuery = query.Encode()
	body, err := p.fetch(ctx, endpoint.String(), "application/json")
	if err != nil {
		return nil, err
	}
	var records map[string]json.RawMessage
	if err := json.Unmarshal(body, &records); err != nil {
		return nil, fmt.Errorf("parse mirror JSON: %w", err)
	}
	if _, hasError := records["error"]; hasError {
		return nil, errors.New("mirror returned an error response")
	}
	return records, nil
}

func (p *libgenAccessProvider) fetch(ctx context.Context, address, accept string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", libgenUserAgent)
	request.Header.Set("Accept", accept)
	client := *p.client
	previousRedirect := client.CheckRedirect
	client.CheckRedirect = func(request *http.Request, via []*http.Request) error {
		if !strings.EqualFold(request.URL.Hostname(), p.baseURL.Hostname()) || request.URL.Scheme != "https" {
			return http.ErrUseLastResponse
		}
		if previousRedirect != nil {
			return previousRedirect(request, via)
		}
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		return nil
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("mirror returned HTTP %d", response.StatusCode)
	}
	const maxBody = 8 << 20
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxBody {
		return nil, errors.New("mirror response exceeded size limit")
	}
	return body, nil
}

func parseLibgenSearchRows(body []byte) []libgenSearchRow {
	document, err := htmlnode.Parse(bytes.NewReader(body))
	if err != nil {
		return nil
	}
	var rows []libgenSearchRow
	var visit func(*htmlnode.Node)
	visit = func(node *htmlnode.Node) {
		if node.Type == htmlnode.ElementNode && strings.EqualFold(node.Data, "tr") {
			if row, ok := parseLibgenRow(node); ok {
				rows = append(rows, row)
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
	}
	visit(document)
	return rows
}

func parseLibgenRow(row *htmlnode.Node) (libgenSearchRow, bool) {
	cells := directChildren(row, "td")
	if len(cells) < 8 {
		return libgenSearchRow{}, false
	}
	result := libgenSearchRow{
		title: cleanLibgenText(firstNonEmpty(linkText(cells[0], "file.php"), nodeText(cells[0]))), author: cleanLibgenText(nodeText(cells[1])),
		pubYear: cleanLibgenText(nodeText(cells[3])), language: cleanLibgenText(nodeText(cells[4])),
		size: cleanLibgenText(nodeText(cells[6])), ext: cleanLibgenText(nodeText(cells[7])),
	}
	var visit func(*htmlnode.Node)
	visit = func(node *htmlnode.Node) {
		if node.Type == htmlnode.ElementNode && strings.EqualFold(node.Data, "a") {
			for _, attr := range node.Attr {
				if strings.EqualFold(attr.Key, "href") {
					parsed, err := url.Parse(html.UnescapeString(attr.Val))
					if err != nil {
						continue
					}
					if result.id == "" && strings.EqualFold(strings.TrimPrefix(parsed.Path, "/"), "file.php") {
						result.id = parsed.Query().Get("id")
					}
					if strings.EqualFold(strings.TrimPrefix(parsed.Path, "/"), "ads.php") && result.md5 == "" {
						result.md5 = parsed.Query().Get("md5")
					}
				}
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
	}
	visit(row)
	if result.id == "" || result.md5 == "" || result.title == "" || !libgenMD5Pattern.MatchString(result.md5) {
		return libgenSearchRow{}, false
	}
	return result, true
}

func linkText(node *htmlnode.Node, filename string) string {
	var found string
	var visit func(*htmlnode.Node)
	visit = func(current *htmlnode.Node) {
		if found != "" {
			return
		}
		if current.Type == htmlnode.ElementNode && strings.EqualFold(current.Data, "a") {
			for _, attr := range current.Attr {
				if strings.EqualFold(attr.Key, "href") {
					parsed, err := url.Parse(html.UnescapeString(attr.Val))
					if err == nil && strings.EqualFold(strings.TrimPrefix(parsed.Path, "/"), filename) {
						found = nodeText(current)
						return
					}
				}
			}
		}
		for child := current.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
	}
	visit(node)
	return found
}

func directChildren(node *htmlnode.Node, tag string) []*htmlnode.Node {
	var children []*htmlnode.Node
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == htmlnode.ElementNode && strings.EqualFold(child.Data, tag) {
			children = append(children, child)
		}
	}
	return children
}

func nodeText(node *htmlnode.Node) string {
	var builder strings.Builder
	var visit func(*htmlnode.Node)
	visit = func(current *htmlnode.Node) {
		if current.Type == htmlnode.TextNode {
			builder.WriteString(current.Data)
		}
		for child := current.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
	}
	visit(node)
	return builder.String()
}

func cleanLibgenText(value string) string {
	return strings.Join(strings.Fields(html.UnescapeString(value)), " ")
}

func normalizedISBNs(values []string) []string {
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		var normalized strings.Builder
		for _, r := range strings.ToUpper(value) {
			if r >= '0' && r <= '9' || r == 'X' {
				normalized.WriteRune(r)
			}
		}
		candidate := normalized.String()
		if len(candidate) != 10 && len(candidate) != 13 {
			continue
		}
		if _, exists := seen[candidate]; exists {
			continue
		}
		result = append(result, candidate)
		seen[candidate] = struct{}{}
	}
	return result
}

func extractEditionISBNs(fields map[string]libgenEditionField) []string {
	var values []string
	for key, field := range fields {
		name := strings.ToLower(key + " " + field.Name)
		if !strings.Contains(name, "isbn") && !strings.Contains(name, "identifier") {
			continue
		}
		for _, match := range libgenISBNPattern.FindAllString(field.Value, -1) {
			values = append(values, match)
		}
	}
	return normalizedISBNs(values)
}

func normalizedDisplayISBNs(values []string) []string {
	return normalizedISBNs(values)
}

func intersectsISBNs(left, right []string) bool {
	set := make(map[string]struct{}, len(left))
	for _, value := range left {
		set[value] = struct{}{}
	}
	for _, value := range right {
		if _, ok := set[value]; ok {
			return true
		}
	}
	return false
}

func rankLibgenOptions(options []books.AccessOption, request books.AccessOptionsRequest) []books.AccessOption {
	title := normalizeLibgenMatch(request.Title)
	authors := make([]string, 0, len(request.Authors))
	for _, author := range request.Authors {
		if normalized := normalizeLibgenMatch(author); normalized != "" {
			authors = append(authors, normalized)
		}
	}
	sort.SliceStable(options, func(i, j int) bool {
		leftTitle := normalizeLibgenMatch(options[i].Title)
		rightTitle := normalizeLibgenMatch(options[j].Title)
		leftTitleMatch, rightTitleMatch := leftTitle == title, rightTitle == title
		if leftTitleMatch != rightTitleMatch {
			return leftTitleMatch
		}
		leftAuthorMatch := matchesAnyAuthor(options[i].Authors, authors)
		rightAuthorMatch := matchesAnyAuthor(options[j].Authors, authors)
		if leftAuthorMatch != rightAuthorMatch {
			return leftAuthorMatch
		}
		if options[i].Format != options[j].Format {
			return options[i].Format < options[j].Format
		}
		return options[i].SizeBytes < options[j].SizeBytes
	})
	return options
}

func matchesAnyAuthor(resultAuthors, requestAuthors []string) bool {
	for _, resultAuthor := range resultAuthors {
		normalized := normalizeLibgenMatch(resultAuthor)
		for _, requestAuthor := range requestAuthors {
			if normalized == requestAuthor || strings.Contains(normalized, requestAuthor) || strings.Contains(requestAuthor, normalized) {
				return true
			}
		}
	}
	return false
}

func normalizeLibgenMatch(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var builder strings.Builder
	space := false
	for _, r := range value {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if space && builder.Len() > 0 {
				builder.WriteByte(' ')
			}
			builder.WriteRune(r)
			space = false
		} else {
			space = true
		}
	}
	return builder.String()
}

func splitAuthors(value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	for _, separator := range []string{";", " & ", " and "} {
		if strings.Contains(strings.ToLower(value), strings.ToLower(separator)) {
			parts := strings.Split(value, separator)
			var authors []string
			for _, part := range parts {
				if part = strings.TrimSpace(part); part != "" {
					authors = append(authors, part)
				}
			}
			if len(authors) > 1 {
				return authors
			}
		}
	}
	return []string{value}
}

func parseYearString(value string) *int {
	for _, token := range strings.Fields(value) {
		if year, err := strconv.Atoi(token); err == nil && year >= 1000 && year <= 2100 {
			return &year
		}
	}
	return nil
}

func parseLibgenSize(value string) int64 {
	fields := strings.Fields(strings.ToLower(strings.ReplaceAll(value, ",", "")))
	if len(fields) == 0 {
		return 0
	}
	amount, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || amount < 0 {
		return 0
	}
	unit := "b"
	if len(fields) > 1 {
		unit = strings.TrimSuffix(fields[1], "s")
	}
	multiplier := float64(1)
	switch unit {
	case "kb", "kib":
		multiplier = 1024
	case "mb", "mib":
		multiplier = 1024 * 1024
	case "gb", "gib":
		multiplier = 1024 * 1024 * 1024
	case "b", "byte":
	default:
		return 0
	}
	return int64(amount * multiplier)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

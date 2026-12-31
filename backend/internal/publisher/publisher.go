package publisher

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"neeraj-portfolio/backend/internal/content"
)

type Result struct {
	Platform string `json:"platform"`
	ID       string `json:"id,omitempty"`
	URL      string `json:"url,omitempty"`
	Draft    bool   `json:"draft"`
	// Images is how many images were attached. Warning explains why a post
	// went out with fewer images than the bundle carries.
	Images  int    `json:"images,omitempty"`
	Warning string `json:"warning,omitempty"`
}

type Client struct {
	httpClient *http.Client
	// LocalRoot, when set, is the repository checkout that bundle image paths
	// are read from before falling back to their public URLs.
	LocalRoot string
}

const (
	maxLinkedInImages = 4
	maxImageBytes     = 8 << 20
)

// LinkedIn's "little" commentary format reserves these characters for mentions/hashtags;
// unescaped occurrences silently truncate or corrupt the rendered post.
var littleTextEscaper = strings.NewReplacer(
	`\`, `\\`,
	"|", `\|`,
	"{", `\{`,
	"}", `\}`,
	"@", `\@`,
	"[", `\[`,
	"]", `\]`,
	"(", `\(`,
	")", `\)`,
	"<", `\<`,
	">", `\>`,
	"#", `\#`,
	"*", `\*`,
	"_", `\_`,
	"~", `\~`,
)

func escapeLittleText(text string) string {
	return littleTextEscaper.Replace(text)
}

func NewClient(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{httpClient: httpClient}
}

// ErrDEVSkipped is returned when a post is not the kind DEV gets: career and
// opinion posts, and posts without a technical topic tag, stay off DEV.
var ErrDEVSkipped = errors.New("not published to DEV")

func (c *Client) PublishDEV(ctx context.Context, bundle content.Bundle, apiKey string, publish bool) (Result, error) {
	if apiKey == "" {
		return Result{}, errors.New("DEVTO_API_KEY is required")
	}
	if reason := content.DEVSkipReason(bundle); reason != "" {
		return Result{}, fmt.Errorf("%w: %s", ErrDEVSkipped, reason)
	}
	article := map[string]any{
		"title": bundle.Title, "body_markdown": content.StripLeadingTitle(bundle.Article), "published": publish,
		"description": bundle.Description, "tags": strings.Join(content.DEVTags(bundle.Tags), ","),
	}
	if bundle.CanonicalURL != "" {
		article["canonical_url"] = bundle.CanonicalURL
	}
	if cover := devCoverURL(bundle); cover != "" {
		article["main_image"] = cover
	}
	// DEV shows how much AI was involved in an article and asks API clients
	// to say so. A bundle that does not state a level is sent as before.
	disclosure, err := bundle.DEVAIDisclosure()
	if err != nil {
		return Result{}, err
	}
	if disclosure != "" {
		article["ai_disclosure_level"] = disclosure
	}
	payload := map[string]any{"article": article}
	request, err := newJSONRequest(ctx, http.MethodPost, "https://dev.to/api/articles", payload)
	if err != nil {
		return Result{}, err
	}
	request.Header.Set("api-key", apiKey)
	request.Header.Set("accept", "application/vnd.forem.api-v1+json")

	var response struct {
		ID           int    `json:"id"`
		URL          string `json:"url"`
		AIDisclosure string `json:"ai_disclosure_level"`
	}
	if err := c.do(request, &response); err != nil {
		return Result{}, fmt.Errorf("publish DEV article: %w", err)
	}
	result := Result{Platform: "devto", ID: fmt.Sprint(response.ID), URL: response.URL, Draft: !publish}
	// The article is already live, so a disclosure DEV did not record is a
	// warning to act on, not a failure to retry.
	if disclosure != "" && response.AIDisclosure != disclosure {
		result.Warning = fmt.Sprintf("DEV recorded the AI disclosure as %q instead of %q; set it on the article by hand", response.AIDisclosure, disclosure)
	}
	return result, nil
}

// siteBlogPrefix is where published posts live; each one serves a generated
// title card at <post URL>/opengraph-image.
const siteBlogPrefix = "https://neerajsinghi.com/blogs/"

// devCoverURL picks the DEV cover: the bundle's rendered cover card, or the
// site's Open Graph card for posts that have none (anything written in the
// admin console or published by the scheduler), so no article ships bare.
func devCoverURL(bundle content.Bundle) string {
	if bundle.Cover != nil && bundle.Cover.URL != "" {
		return bundle.Cover.URL
	}
	canonical := strings.TrimRight(bundle.CanonicalURL, "/")
	if strings.HasPrefix(canonical, siteBlogPrefix) && len(canonical) > len(siteBlogPrefix) {
		return canonical + "/opengraph-image"
	}
	return ""
}

func (c *Client) PublishLinkedIn(ctx context.Context, bundle content.Bundle, token, authorURN, version string) (Result, error) {
	if token == "" || authorURN == "" || version == "" {
		return Result{}, errors.New("LINKEDIN_ACCESS_TOKEN, LINKEDIN_AUTHOR_URN, and LINKEDIN_VERSION are required")
	}
	if strings.Contains(bundle.LinkedIn, "{{CANONICAL_URL}}") {
		return Result{}, errors.New("linkedin post still contains {{CANONICAL_URL}}; publish the article first or set canonical_url")
	}
	headers := map[string]string{"Authorization": "Bearer " + token, "Linkedin-Version": version, "X-Restli-Protocol-Version": "2.0.0"}

	// An article link in the post body costs reach, so it goes in the first
	// comment and the body keeps only the text and hashtags.
	text, link := linkedInText(bundle)
	hashtags := bundle.LinkedInHashtags()
	payload := map[string]any{
		"author": authorURN, "commentary": linkedInCommentary(text, hashtags), "visibility": "PUBLIC",
		"distribution":   map[string]any{"feedDistribution": "MAIN_FEED", "targetEntities": []any{}, "thirdPartyDistributionChannels": []any{}},
		"lifecycleState": "PUBLISHED", "isReshareDisabledByAuthor": false,
	}

	// Images are an enhancement: if they cannot be uploaded, or LinkedIn
	// rejects the post that carries them, the text post still goes out.
	media, warning := c.uploadLinkedInImages(ctx, bundle.LinkedInImages(), authorURN, headers)
	images := len(media)
	var id string
	var err error
	if images > 0 {
		if images == 1 {
			payload["content"] = map[string]any{"media": media[0]}
		} else {
			payload["content"] = map[string]any{"multiImage": map[string]any{"images": media}}
		}
		if id, err = c.createLinkedInPost(ctx, payload, headers); err != nil {
			warning = strings.TrimSpace(warning + " posted without images: " + err.Error() + ";")
			delete(payload, "content")
			images, id = 0, ""
		}
	}
	if id == "" {
		if id, err = c.createLinkedInPost(ctx, payload, headers); err != nil {
			return Result{}, err
		}
	}

	if link != "" {
		// Commenting needs a permission some member tokens lack. The link must
		// not be lost, so fall back to editing it into the post body.
		if commentErr := c.commentOnLinkedInPost(ctx, id, authorURN, "Full write-up: "+link, headers); commentErr != nil {
			withLink := linkedInCommentary(textWithLink(text, link), hashtags)
			if updateErr := c.updateLinkedInCommentary(ctx, id, withLink, headers); updateErr != nil {
				warning = strings.TrimSpace(warning + " article link is missing from the post: comment failed (" + commentErr.Error() + ") and so did the edit (" + updateErr.Error() + ");")
			} else {
				warning = strings.TrimSpace(warning + " article link placed in the post body because the comment failed: " + commentErr.Error() + ";")
			}
		}
	}
	return Result{Platform: "linkedin", ID: id, URL: "https://www.linkedin.com/feed/update/" + id, Images: images, Warning: warning}, nil
}

var (
	markdownFence   = regexp.MustCompile("(?m)^[ \\t]*```[A-Za-z0-9_+-]*[ \\t]*\\n?")
	markdownImage   = regexp.MustCompile(`!\[[^\]]*\]\((https?://[^)\s]+)\)`)
	markdownLink    = regexp.MustCompile(`\[([^\]]+)\]\((https?://[^)\s]+)\)`)
	markdownBold    = regexp.MustCompile(`(\*\*|__)(.+?)(\*\*|__)`)
	markdownStrike  = regexp.MustCompile(`~~(.+?)~~`)
	markdownRule    = regexp.MustCompile(`(?m)^[ \t]*(?:-{3,}|\*{3,}|_{3,})[ \t]*$`)
	markdownHeading = regexp.MustCompile(`(?m)^[ \t]*#{1,6}[ \t]+`)
	markdownQuote   = regexp.MustCompile(`(?m)^[ \t]*>[ \t]?`)
	markdownBullet  = regexp.MustCompile(`(?m)^[ \t]*[-*][ \t]+`)
	// Emphasis counts only when the markers hug the text and sit at word
	// edges, so snake_case names and "2 * 3" keep their symbols.
	markdownStarEmphasis  = regexp.MustCompile(`(^|[^\w*])\*([^\s*](?:[^*\n]*[^\s*])?)\*($|[^\w*])`)
	markdownUnderEmphasis = regexp.MustCompile(`(^|[^\w_])_([^\s_](?:[^_\n]*[^\s_])?)_($|[^\w_])`)
	spareBlankLines       = regexp.MustCompile(`\n{3,}`)
	paragraphBreak        = regexp.MustCompile(`\n[ \t]*\n`)
	boldLeadIn            = regexp.MustCompile(`^[ \t]*(?:\*\*|__)([^*_\n][^\n]*?)(?:\*\*|__)[ \t]*`)
)

// numberLeadIns gives each paragraph that opens with a bold label a numbered
// line of its own, so the points of a list post still stand out once the
// bold markers are gone. A post with fewer than two such paragraphs is left
// alone.
func numberLeadIns(text string) string {
	paragraphs := paragraphBreak.Split(text, -1)
	var labelled []int
	for index, paragraph := range paragraphs {
		if boldLeadIn.MatchString(paragraph) {
			labelled = append(labelled, index)
		}
	}
	if len(labelled) < 2 {
		return text
	}
	for number, index := range labelled {
		match := boldLeadIn.FindStringSubmatch(paragraphs[index])
		line := fmt.Sprintf("%d. %s", number+1, strings.TrimSpace(match[1]))
		if rest := strings.TrimSpace(paragraphs[index][len(match[0]):]); rest != "" {
			line += "\n" + rest
		}
		paragraphs[index] = line
	}
	return strings.Join(paragraphs, "\n\n")
}

// plainLinkedInText removes Markdown, which LinkedIn shows as literal symbols.
// Bold labels that open two or more paragraphs become numbered lines instead.
func plainLinkedInText(text string) string {
	text = markdownFence.ReplaceAllString(text, "")
	text = markdownImage.ReplaceAllString(text, "")
	text = markdownLink.ReplaceAllString(text, "$1 $2")
	text = numberLeadIns(text)
	text = markdownBold.ReplaceAllString(text, "$2")
	text = markdownStrike.ReplaceAllString(text, "$1")
	text = markdownRule.ReplaceAllString(text, "")
	text = markdownHeading.ReplaceAllString(text, "")
	text = markdownQuote.ReplaceAllString(text, "")
	text = markdownBullet.ReplaceAllString(text, "• ")
	// A match takes the character after its closing marker, so a second pass
	// catches emphasis that starts right there ("*one* *two*").
	for pass := 0; pass < 2; pass++ {
		text = markdownStarEmphasis.ReplaceAllString(text, "$1$2$3")
		text = markdownUnderEmphasis.ReplaceAllString(text, "$1$2$3")
	}
	text = strings.ReplaceAll(text, "`", "")
	return strings.TrimSpace(spareBlankLines.ReplaceAllString(text, "\n\n"))
}

// linkedInText returns the post body and, for an article bundle, the link to
// publish separately. The link is taken out of the body wherever it appears.
func linkedInText(bundle content.Bundle) (string, string) {
	text := bundle.LinkedIn
	link := ""
	if bundle.Type != "linkedin" && bundle.CanonicalURL != "" {
		link = bundle.CanonicalURL
		text = strings.ReplaceAll(text, link, "")
	}
	return plainLinkedInText(text), link
}

var commentsPointer = regexp.MustCompile(`(?i)\bin the (first )?comments?\b`)

// textWithLink puts the article link in the post body, for when it could not
// be posted as a comment. The closing line that sends readers to the comments
// would then point at nothing, so it gives way to one that introduces the link.
func textWithLink(text, link string) string {
	text = strings.TrimSpace(text)
	if cut := strings.LastIndexByte(text, '\n'); commentsPointer.MatchString(text[cut+1:]) {
		text = strings.TrimSpace(text[:cut+1])
	}
	if text == "" {
		return "Full write-up:\n" + link
	}
	return text + "\n\nFull write-up:\n" + link
}

// linkedInCommentary escapes the body for LinkedIn's "little" format and
// appends hashtags as hashtag templates, the form that renders as real tags.
func linkedInCommentary(text string, hashtags []string) string {
	commentary := escapeLittleText(text)
	if len(hashtags) == 0 {
		return commentary
	}
	templates := make([]string, 0, len(hashtags))
	for _, hashtag := range hashtags {
		templates = append(templates, `{hashtag|\#|`+hashtag+`}`)
	}
	return commentary + "\n\n" + strings.Join(templates, " ")
}

func (c *Client) commentOnLinkedInPost(ctx context.Context, postURN, authorURN, text string, headers map[string]string) error {
	endpoint := "https://api.linkedin.com/rest/socialActions/" + url.QueryEscape(postURN) + "/comments"
	request, err := newJSONRequest(ctx, http.MethodPost, endpoint, map[string]any{
		"actor": authorURN, "object": postURN, "message": map[string]any{"text": text},
	})
	if err != nil {
		return err
	}
	return c.send(request, headers, "comment on LinkedIn post")
}

func (c *Client) updateLinkedInCommentary(ctx context.Context, postURN, commentary string, headers map[string]string) error {
	request, err := newJSONRequest(ctx, http.MethodPost, "https://api.linkedin.com/rest/posts/"+url.QueryEscape(postURN),
		map[string]any{"patch": map[string]any{"$set": map[string]any{"commentary": commentary}}})
	if err != nil {
		return err
	}
	request.Header.Set("X-RestLi-Method", "PARTIAL_UPDATE")
	return c.send(request, headers, "update LinkedIn post")
}

// send performs a request whose response body is not needed.
func (c *Client) send(request *http.Request, headers map[string]string, action string) error {
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response, err := c.httpClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(response.Body, 1024))
		return fmt.Errorf("%s: HTTP %d: %s", action, response.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}

func (c *Client) createLinkedInPost(ctx context.Context, payload map[string]any, headers map[string]string) (string, error) {
	request, err := newJSONRequest(ctx, http.MethodPost, "https://api.linkedin.com/rest/posts", payload)
	if err != nil {
		return "", err
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response, err := c.httpClient.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		raw, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return "", fmt.Errorf("publish LinkedIn post: HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(raw)))
	}
	return response.Header.Get("x-restli-id"), nil
}

// uploadLinkedInImages uploads each image through LinkedIn's Images API and
// returns the media entries for the post. Any failure abandons images
// entirely so a post never ships with a partial, confusing set.
func (c *Client) uploadLinkedInImages(ctx context.Context, images []content.Visual, authorURN string, headers map[string]string) ([]map[string]any, string) {
	if len(images) > maxLinkedInImages {
		images = images[:maxLinkedInImages]
	}
	media := make([]map[string]any, 0, len(images))
	for _, image := range images {
		data, err := c.loadImage(ctx, image)
		if err != nil {
			return nil, fmt.Sprintf("image %q not attached: %v;", image.ID, err)
		}
		urn, err := c.uploadLinkedInImage(ctx, data, authorURN, headers)
		if err != nil {
			return nil, fmt.Sprintf("image %q not attached: %v;", image.ID, err)
		}
		entry := map[string]any{"id": urn}
		if alt := []rune(strings.TrimSpace(image.Alt)); len(alt) > 0 {
			if len(alt) > 300 {
				alt = alt[:300]
			}
			entry["altText"] = string(alt)
		}
		media = append(media, entry)
	}
	return media, ""
}

func (c *Client) uploadLinkedInImage(ctx context.Context, data []byte, authorURN string, headers map[string]string) (string, error) {
	request, err := newJSONRequest(ctx, http.MethodPost, "https://api.linkedin.com/rest/images?action=initializeUpload",
		map[string]any{"initializeUploadRequest": map[string]any{"owner": authorURN}})
	if err != nil {
		return "", err
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	var initialized struct {
		Value struct {
			UploadURL string `json:"uploadUrl"`
			Image     string `json:"image"`
		} `json:"value"`
	}
	if err := c.do(request, &initialized); err != nil {
		return "", fmt.Errorf("initialize LinkedIn image upload: %w", err)
	}
	if initialized.Value.UploadURL == "" || initialized.Value.Image == "" {
		return "", errors.New("LinkedIn image upload response is missing uploadUrl or image")
	}

	upload, err := http.NewRequestWithContext(ctx, http.MethodPut, initialized.Value.UploadURL, bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	upload.Header.Set("Authorization", headers["Authorization"])
	upload.Header.Set("Content-Type", "application/octet-stream")
	response, err := c.httpClient.Do(upload)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(response.Body, 1024))
		return "", fmt.Errorf("upload LinkedIn image: HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(raw)))
	}
	return initialized.Value.Image, nil
}

// loadImage reads the image from the local checkout when available and
// otherwise downloads it from its public URL.
func (c *Client) loadImage(ctx context.Context, image content.Visual) ([]byte, error) {
	if c.LocalRoot != "" && image.Path != "" && filepath.IsLocal(filepath.FromSlash(image.Path)) {
		if data, err := os.ReadFile(filepath.Join(c.LocalRoot, filepath.FromSlash(image.Path))); err == nil {
			return data, nil
		}
	}
	if image.URL == "" {
		return nil, errors.New("no local file or URL")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, image.URL, nil)
	if err != nil {
		return nil, err
	}
	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download image: HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxImageBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > maxImageBytes {
		return nil, errors.New("image is empty or larger than 8 MB")
	}
	return data, nil
}

func newJSONRequest(ctx context.Context, method, url string, payload any) (*http.Request, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	return request, nil
}

func (c *Client) do(request *http.Request, output any) error {
	response, err := c.httpClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return fmt.Errorf("HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(raw)))
	}
	return json.NewDecoder(response.Body).Decode(output)
}

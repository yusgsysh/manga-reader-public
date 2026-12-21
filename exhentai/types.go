// Package exhentai parses the HTML pages served by ExHentai/E-Hentai and
// builds the query values those pages use. It has no HTTP client or cookie
// handling: callers fetch bytes themselves and hand them to the Parse
// functions, which keeps session and cache policy outside this package.
package exhentai

import "net/url"

// SearchResult represents a parsed search or gallery listing result.
type SearchResult struct {
	Domain    string
	GalleryID int
	Token     string
	Cat       string
	Cover     string
	Posted    string
	Rating    float64
	URL       string
	Title     string
	Tags      []string
	Uploader  string
	Pages     int
}

// GalleryDetail represents parsed gallery detail page data.
type GalleryDetail struct {
	Domain       string
	GalleryID    int
	Token        string
	Cover        string
	Title        string
	TitleJpn     string
	Cat          string
	Uploader     string
	Posted       string
	Parent       int
	Visible      string
	Language     string
	Translated   string
	FileSize     string
	Length       int
	Favorited    int
	RatingCount  int
	Rating       float64
	TorrentCount int
	Tags         []TagItem
}

// TagItem is one tag parsed from a gallery detail page's tag table.
type TagItem struct {
	Namespace string
	Name      string
}

// GalleryPageThumb describes where a page thumbnail lives inside the gallery's
// sprite image. The site renders thumbnails with a CSS background-position, so
// the visible cell is (X, Y) with size (Width, Height) in sprite pixels.
type GalleryPageThumb struct {
	SpriteURL string `json:"sprite_url"`
	X         int    `json:"x"`
	Y         int    `json:"y"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
}

// ListingNavOptions carries the upstream "Jump/Seek" query parameters. Seek is a
// date expression (YYYY, YY-MM or YYYY-MM-DD); Jump is a relative offset
// (e.g. 3d, 1w, 6m, 1y).
type ListingNavOptions struct {
	Seek string
	Jump string
}

// Apply merges the navigation parameters into an existing query.
func (n *ListingNavOptions) Apply(q url.Values) {
	if n == nil {
		return
	}
	if n.Seek != "" {
		q.Set("seek", n.Seek)
	}
	if n.Jump != "" {
		q.Set("jump", n.Jump)
	}
}

// cursorFromURL extracts the gid cursor from a prevurl/nexturl value.
func cursorFromURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if v := u.Query().Get("next"); v != "" {
		return v
	}
	return u.Query().Get("prev")
}

// ListingNav is the navigation metadata parsed from a listing page. It lets
// clients build a Jump/Seek UI: Prev/Next are the neighbouring cursor ids and
// the date/range fields describe the seekable span.
type ListingNav struct {
	Prev      string `json:"prev"`
	Next      string `json:"next"`
	MinDate   string `json:"min_date"`
	MaxDate   string `json:"max_date"`
	RangeMin  int    `json:"range_min"`
	RangeMax  int    `json:"range_max"`
	RangeSpan int    `json:"range_span"`
}

// SearchOptions controls the advanced search parameters encoded by
// BuildSearchQuery.
type SearchOptions struct {
	Tags []string

	MinPages  *int
	MaxPages  *int
	MinRating *int

	HasTorrent      bool
	IncludeExpunged bool

	DisableLanguageFilter bool
	DisableUploaderFilter bool
	DisableTagFilter      bool
}

// UserTag is one tag row on the source My Tags page. Tag is the full
// "namespace:name" form from the preview title attribute.
type UserTag struct {
	TagID  int64
	Tag    string
	Watch  bool
	Hide   bool
	Color  string // "" means the default colour for the tag's state
	Weight int
}

// MyTagsSnapshot is a parsed /mytags page: the account credentials, the
// active tagset, and every row currently configured on the source.
type MyTagsSnapshot struct {
	APIUID      int64
	APIKey      string
	TagsetID    int
	TagsetColor string
	Tags        []UserTag
}

// GalleryTorrent is one torrent entry from the ExHentai gallery torrents page.
type GalleryTorrent struct {
	GTID      string `json:"gtid"`
	Name      string `json:"name"`
	Size      string `json:"size"`
	Posted    string `json:"posted"`
	Seeds     int    `json:"seeds"`
	Peers     int    `json:"peers"`
	Downloads int    `json:"downloads"`
	Uploader  string `json:"uploader"`

	// DownloadURL is the upstream redistributable .torrent link. It is resolved
	// and proxied server-side, never exposed to API clients.
	DownloadURL string `json:"-"`
}

// GalleryTorrentInfo is the expanded "Information" view of one torrent: tracker
// stats, the personal/redistributable download links and the uploader comment.
type GalleryTorrentInfo struct {
	Posted       string `json:"posted"`
	Seeds        int    `json:"seeds"`
	Uploader     string `json:"uploader"`
	Dlers        int    `json:"dlers"`
	Size         string `json:"size"`
	Completes    int    `json:"completes"`
	Comments     string `json:"comments"`
	Personalized bool   `json:"personalized"`
}

// TorrentInfo is the expanded "Information" view plus the raw personal and
// redistributable download links parsed from the response page.
type TorrentInfo struct {
	Info               GalleryTorrentInfo
	PersonalizedURL    string
	RedistributableURL string
}

// DetailClass classifies a gallery detail document while it is parsed.
type DetailClass int

const (
	// DetailOK is a regular gallery detail page.
	DetailOK DetailClass = iota
	// DetailSadPanda is the empty ExHentai rejection page.
	DetailSadPanda
	// DetailIPBanned carries the temporary IP-ban marker.
	DetailIPBanned
)

// ListPage is the result of one streaming pass over a listing or search page.
type ListPage struct {
	Results       []SearchResult
	ResultsFound  bool
	Nav           ListingNav
	NextURL       string
	SearchTotal   int
	SearchTotalOK bool
	NoHits        string
}

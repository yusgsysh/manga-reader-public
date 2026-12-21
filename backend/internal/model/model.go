package model

import (
	"strconv"
	"strings"
	"time"

	exhentaiparser "github.com/yusgsysh/manga-reader-public/exhentai"
)

// GalleryMetadata from the official ExHentai API.
type GalleryMetadata struct {
	GID          int      `json:"gid"`
	Token        string   `json:"token"`
	ArchiverKey  string   `json:"archiver_key"`
	Title        string   `json:"title"`
	TitleJpn     string   `json:"title_jpn"`
	Category     string   `json:"category"`
	Thumb        string   `json:"thumb"`
	Uploader     string   `json:"uploader"`
	Posted       string   `json:"posted"`
	FileCount    string   `json:"filecount"`
	FileSize     int      `json:"filesize"`
	Expunged     bool     `json:"expunged"`
	Rating       string   `json:"rating"`
	TorrentCount string   `json:"torrentcount"`
	Tags         []string `json:"tags"`
	ParentGId    string   `json:"parent_gid"`
	ParentKey    string   `json:"parent_key"`
	FirstGId     string   `json:"first_gid"`
	FirstKey     string   `json:"first_key"`
	Error        string   `json:"error,omitempty"`
}

// Gallery is the API response structure.
type Gallery struct {
	ID          int64           `json:"id"`
	Token       string          `json:"token"`
	Title       string          `json:"title"`
	TitleJPN    string          `json:"title_jpn"`
	Category    GalleryCategory `json:"category"`
	Thumbnail   string          `json:"thumbnail"`
	PageCount   int             `json:"page_count"`
	Rating      float64         `json:"rating"`
	RatingCount int             `json:"rating_count"`
	Uploader    string          `json:"uploader"`
	PostedAt    *time.Time      `json:"posted_at,omitempty"`
	Tags        []Tag           `json:"tags"`
	FileSize    string          `json:"file_size,omitempty"`
	Expunged    bool            `json:"expunged,omitempty"`
}

type GalleryCategory string

const (
	CategoryDoujinshi GalleryCategory = "doujinshi"
	CategoryManga     GalleryCategory = "manga"
	CategoryArtistCG  GalleryCategory = "artistcg"
	CategoryGameCG    GalleryCategory = "gamecg"
	CategoryWestern   GalleryCategory = "western"
	CategoryImageSet  GalleryCategory = "image-set"
	CategoryCosplay   GalleryCategory = "cosplay"
	CategoryAsianPorn GalleryCategory = "asianporn"
	CategoryNonH      GalleryCategory = "non-h"
	CategoryMisc      GalleryCategory = "misc"
	CategoryOther     GalleryCategory = "other"
)

func MapCategory(raw string) GalleryCategory {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "doujinshi":
		return CategoryDoujinshi
	case "manga":
		return CategoryManga
	case "artist cg":
		return CategoryArtistCG
	case "game cg":
		return CategoryGameCG
	case "western":
		return CategoryWestern
	case "image set":
		return CategoryImageSet
	case "cosplay":
		return CategoryCosplay
	case "asian porn":
		return CategoryAsianPorn
	case "non-h":
		return CategoryNonH
	case "miscellaneous":
		return CategoryMisc
	default:
		return CategoryOther
	}
}

type Tag struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

func ParseTags(rawTags []string) []Tag {
	tags := make([]Tag, 0, len(rawTags))
	for _, raw := range rawTags {
		parts := strings.SplitN(raw, ":", 2)
		if len(parts) == 2 {
			tags = append(tags, Tag{
				Namespace: parts[0],
				Name:      parts[1],
			})
		} else if len(parts) == 1 && parts[0] != "" {
			tags = append(tags, Tag{
				Namespace: "",
				Name:      parts[0],
			})
		}
	}
	return tags
}

func ConvertMetadataToGallery(meta *GalleryMetadata) *Gallery {
	g := &Gallery{
		ID:        int64(meta.GID),
		Token:     meta.Token,
		Title:     meta.Title,
		TitleJPN:  meta.TitleJpn,
		Category:  MapCategory(meta.Category),
		Thumbnail: meta.Thumb,
		Uploader:  meta.Uploader,
		Tags:      ParseTags(meta.Tags),
		Expunged:  meta.Expunged,
	}

	if v, err := strconv.ParseFloat(meta.Rating, 64); err == nil {
		g.Rating = v
	}

	if v, err := strconv.Atoi(meta.FileCount); err == nil {
		g.PageCount = v
	}

	if meta.Posted != "" {
		if ts, err := strconv.ParseInt(meta.Posted, 10, 64); err == nil {
			t := time.Unix(ts, 0)
			g.PostedAt = &t
		}
	}

	return g
}

// Parser-produced shapes live in the standalone exhentai module; aliases keep
// the application model package as the single import for handlers.
type (
	SearchResult       = exhentaiparser.SearchResult
	GalleryDetail      = exhentaiparser.GalleryDetail
	TagItem            = exhentaiparser.TagItem
	GalleryTorrent     = exhentaiparser.GalleryTorrent
	GalleryTorrentInfo = exhentaiparser.GalleryTorrentInfo
)

// Tag preference actions. A tag is either liked (shown blue) or disliked
// (shown red); tags without a preference keep their default appearance.
const (
	TagActionLike    = "like"
	TagActionDislike = "dislike"
)

// TagPreference is a user preference for a single tag (`namespace:name`).
// Weight mirrors ExHentai My Tags: like rules are >= 0, dislike rules are
// <= 0; it only orders tags (strongest first), it never filters locally.
type TagPreference struct {
	Tag    string `json:"tag"`
	Action string `json:"action"`
	Weight int    `json:"weight"`
}

// TagSettingsResponse is the payload of GET/PUT /api/tag-settings.
type TagSettingsResponse struct {
	Tags []TagPreference `json:"tags"`
}

// TagSyncResult is the payload of POST /api/tag-settings/sync: source rows
// added/updated/deleted, local rows pulled from the source, what remains
// pending deletion (locally-deleted rows not yet confirmed for the source),
// unresolved conflicts the user must resolve, and per-tag failures. Tags is
// the post-sync local rule list so clients can reseed after pulls.
type TagSyncResult struct {
	Added          int               `json:"added"`
	Updated        int               `json:"updated"`
	Deleted        int               `json:"deleted"`
	Pulled         int               `json:"pulled"`
	Unchanged      int               `json:"unchanged"`
	PendingDeletes []string          `json:"pending_deletes"`
	Conflicts      []TagSyncConflict `json:"conflicts"`
	Failed         []TagSyncFailure  `json:"failed"`
	Tags           []TagPreference   `json:"tags"`
}

// TagSyncConflict reports a tag both sides changed since the last sync.
// Local/Remote hold the normalized rule on each side; nil means the tag was
// deleted on that side. The client asks the user which side to keep and
// re-runs sync with conflict_resolution.
type TagSyncConflict struct {
	Tag    string         `json:"tag"`
	Local  *TagPreference `json:"local"`
	Remote *TagPreference `json:"remote"`
}

// TagSyncFailure reports one tag the sync could not apply on the source.
type TagSyncFailure struct {
	Tag   string `json:"tag"`
	Error string `json:"error"`
}

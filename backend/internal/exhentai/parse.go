package exhentai

import parser "github.com/yusgsysh/manga-reader-public/exhentai"

// The pure HTML/URL parsing helpers live in the standalone exhentai module.
// Thin wrappers keep this package's existing internal API stable.

func ParseStars(stars string) float64 { return parser.ParseStars(stars) }

func ParseGalleryURL(u string) (domain, gId, gToken string) {
	return parser.ParseGalleryURL(u)
}

func BuildCategoryFilter(categories []string) string {
	return parser.BuildCategoryFilter(categories)
}

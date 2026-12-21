# exhentai

Standalone Go module for parsing ExHentai/E-Hentai HTML documents and building
the query values those pages use. It is pure parsing code: no HTTP client,
cookie handling, cache policy, or server integration. Callers fetch the page
bytes with their own authenticated client and pass them to a `Parse*`
function.

```go
import "github.com/yusgsysh/manga-reader-public/exhentai"

detail, class := exhentai.ParseGalleryDetail(galleryURL, pageBytes)
switch class {
case exhentai.DetailSadPanda:
    // rejected session page
case exhentai.DetailIPBanned:
    // temporary IP ban marker
}
```

## Public API

- **Gallery detail**: `ParseGalleryDetail` returns `GalleryDetail` plus a
  `DetailClass` (`DetailOK`, `DetailSadPanda`, `DetailIPBanned`).
- **Gallery pages**: `ParseGalleryDocument`, `ExtractGalleryPages`,
  `GalleryTotalImages`, `PageURLGalleryID`.
- **Listings and search pages**: `ParseListPage`, `ParseGalleryList`,
  `ParseSearchResults`, `ParseSearchTotal`, `ParseSearchTotalText`,
  `ParseListingNav`, `ParseListingNavText`, `ParseListingNavBytes`,
  `ExtractNextURL`, `BuildSearchQuery`.
- **Image pages**: `ParsePageImage`, `BuildNlFallbackURL`.
- **Torrents**: `ParseGalleryTorrents`, `ParseGalleryTorrentInfo`.
- **My Tags**: `ParseMyTags` (returns `ErrMissingCredentials` when the page has
  no `apiuid`/`apikey`).
- **URL and rating helpers**: `ParseGalleryURL`, `ParseStars`,
  `BuildCategoryFilter`.

`ParseListPage` returns a `ListPage` whose `ResultsFound` distinguishes a page
with an empty result table from a page without one; valid callers should check
both `ResultsFound` and `len(Results)`.

The module accepts HTML bytes only. Cookie values, upstream URLs returned by
the parser, and any caching or access policy belong to the caller.

## Development

Requires Go 1.27.

```bash
cd exhentai
gofmt -l .
go test ./...
go vet ./...
```

## Releasing

This module lives in the `exhentai/` subdirectory of the repository and keeps
its own `go.mod`. Release it independently with a module-prefixed Git tag:

```bash
git tag exhentai/v0.1.0
git push origin exhentai/v0.1.0
```

Go resolves `github.com/yusgsysh/manga-reader-public/exhentai@exhentai/v0.1.0`
from that tag; use the same `exhentai/vX.Y.Z` prefix for later releases so the
tag does not collide with root-repository releases. Consumers need no
`replace` directive.

The manga-reader backend consumes the local checkout during monorepo
development:

```go
require github.com/yusgsysh/manga-reader-public/exhentai v0.0.0

replace github.com/yusgsysh/manga-reader-public/exhentai => ../exhentai
```

The repository Dockerfile copies the `exhentai/` module next to the backend
build context so this local `replace` resolves in image builds as well.

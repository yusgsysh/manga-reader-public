package exhentai

// This file is a temporary migration shim: it keeps the remaining goquery
// parsers building on top of the new byte fetching layer. It is removed once
// every parser has been tokenized.

import (
	"bytes"
	"context"
	"net/http"
	"net/url"

	"github.com/PuerkitoBio/goquery"
)

func httpGetDoc(ctx context.Context, client *http.Client, target string) (*goquery.Document, error) {
	data, err := httpGetPage(ctx, client, target)
	if err != nil {
		return nil, err
	}
	return goquery.NewDocumentFromReader(bytes.NewReader(data))
}

func httpGetDocDirect(ctx context.Context, client *http.Client, target string) (*goquery.Document, error) {
	data, err := httpGetPageDirect(ctx, client, target)
	if err != nil {
		return nil, err
	}
	return goquery.NewDocumentFromReader(bytes.NewReader(data))
}

func fetchDoc(ctx context.Context, client *http.Client, target string) (*goquery.Document, error) {
	return httpGetDoc(ctx, client, target)
}

func postFormDoc(ctx context.Context, client *http.Client, target string, form url.Values) (*goquery.Document, error) {
	data, err := postFormPage(ctx, client, target, form)
	if err != nil {
		return nil, err
	}
	return goquery.NewDocumentFromReader(bytes.NewReader(data))
}

func httpPostFormDoc(ctx context.Context, client *http.Client, target string, form url.Values) (*goquery.Document, error) {
	data, err := httpPostFormPage(ctx, client, target, form)
	if err != nil {
		return nil, err
	}
	return goquery.NewDocumentFromReader(bytes.NewReader(data))
}

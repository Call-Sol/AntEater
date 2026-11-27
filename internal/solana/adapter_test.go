package solana

import (
	"context"
	"fmt"
	"testing"
)

type fakeSigs struct {
	pages [][]signatureInfo
	calls int
}

func (f *fakeSigs) getSignatures(context.Context, string, int, string, string) ([]signatureInfo, error) {
	if f.calls >= len(f.pages) {
		return nil, nil
	}
	page := f.pages[f.calls]
	f.calls++
	return page, nil
}

func TestSignaturesSinceStopsAtShortPage(t *testing.T) {
	src := &fakeSigs{pages: [][]signatureInfo{
		{{Signature: "new2"}, {Signature: "new1"}},
	}}
	got, err := signaturesSince(context.Background(), src, "addr", "cursor")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Signature != "new2" || got[1].Signature != "new1" {
		t.Fatalf("%+v", got)
	}
}

func TestSignaturesSinceErrorsWhenPagesNeverReachCursor(t *testing.T) {
	full := make([]signatureInfo, signaturePageLimit)
	for i := range full {
		full[i] = signatureInfo{Signature: fmt.Sprintf("s%d", i)}
	}
	pages := make([][]signatureInfo, maxSignaturePages)
	for i := range pages {
		pages[i] = full
	}
	src := &fakeSigs{pages: pages}
	if _, err := signaturesSince(context.Background(), src, "addr", "cursor"); err == nil {
		t.Fatal("expected page limit error")
	}
}

package server

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"

	"google.golang.org/protobuf/proto"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/datastore"
)

const (
	// defaultPageSize applies when a pagination request omits a size.
	defaultPageSize = 25
	// maxPageSize caps the size a pagination request may ask for, and is
	// the page a request with no pagination gets.
	maxPageSize = 1000
)

// pageOf reads a list request's pagination as a page, for every List RPC,
// so they all agree on what a request means. No pagination asks for the
// first maxPageSize items, never an unbounded list: the response's
// next_cursor says whether more remain.
func pageOf(p *latchkeyv1.PaginationRequest) (datastore.Page, error) {
	if p == nil {
		return datastore.Page{Limit: maxPageSize}, nil
	}
	offset, err := decodeCursor(p.GetCursor())
	if err != nil {
		return datastore.Page{}, invalid(err)
	}
	size := defaultPageSize
	if n := int(p.GetPageSize()); n > 0 {
		size = min(n, maxPageSize)
	}
	return datastore.Page{Offset: offset, Limit: size}, nil
}

// pageResponse describes the page p of a list with total items, n of them
// on this page.
func pageResponse(p datastore.Page, n, total int) *latchkeyv1.PaginationResponse {
	resp := &latchkeyv1.PaginationResponse{Total: int32(total)} //nolint:gosec // a tenant holds far fewer than 2^31 of anything
	// A cursor past the end gives an empty page, whose previous page is the
	// last full one, not another empty one.
	if p.Offset > 0 {
		resp.PreviousCursor = proto.String(encodeCursor(max(min(p.Offset, total)-p.Limit, 0)))
	}
	if p.Offset+n < total {
		resp.NextCursor = proto.String(encodeCursor(p.Offset + n))
	}
	return resp
}

// slicePage cuts items, already in a stable order, to the page p. It is
// for lists served from memory, such as the kinds in the snapshot.
func slicePage[T any](items []T, p datastore.Page) []T {
	start := min(p.Offset, len(items))
	return items[start:min(start+p.Limit, len(items))]
}

// encodeCursor encodes an offset as an opaque cursor.
func encodeCursor(offset int) string {
	return base64.StdEncoding.EncodeToString([]byte(strconv.Itoa(offset)))
}

// decodeCursor reads a cursor back to its offset. No cursor is the first page.
func decodeCursor(cursor string) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	decoded, err := base64.StdEncoding.DecodeString(cursor)
	if err != nil {
		return 0, fmt.Errorf("invalid cursor: %w", err)
	}
	offset, err := strconv.ParseInt(string(decoded), 10, 32)
	if err != nil || offset < 0 {
		return 0, errors.New("invalid cursor")
	}
	return int(offset), nil
}

package server

import (
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"strconv"

	"google.golang.org/protobuf/proto"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

const (
	// defaultPageSize applies when a pagination request omits a size.
	defaultPageSize = 25
	// maxPageSize caps the size a pagination request may ask for.
	maxPageSize = 1000
)

// paginate cuts items to the page p asks for. A nil p means all of them. The
// cursor is an offset, so items must be in a stable order.
func paginate[T any](items []T, p *latchkeyv1.PaginationRequest) ([]T, *latchkeyv1.PaginationResponse, error) {
	total := len(items)
	if p == nil {
		return items, pageResponse(0, total, total), nil
	}
	offset, size, err := pageOf(p)
	if err != nil {
		return nil, nil, err
	}
	offset = min(offset, total)
	end := min(offset+size, total)
	return items[offset:end], pageResponse(offset, size, total), nil
}

// pageOf reads the offset and size of the page p asks for. A nil p asks for
// the first page at the default size.
func pageOf(p *latchkeyv1.PaginationRequest) (offset, size int, err error) {
	offset, err = decodeCursor(p.GetCursor())
	if err != nil {
		return 0, 0, err
	}
	size = defaultPageSize
	if n := int(p.GetPageSize()); n > 0 {
		size = min(n, maxPageSize)
	}
	return offset, size, nil
}

// pageResponse describes the page of size at offset, out of total items.
func pageResponse(offset, size, total int) *latchkeyv1.PaginationResponse {
	resp := &latchkeyv1.PaginationResponse{Total: int32(min(total, math.MaxInt32))} //nolint:gosec // capped to fit
	if offset > 0 {
		resp.PreviousCursor = proto.String(encodeCursor(max(min(offset, total)-size, 0)))
	}
	if end := offset + size; end < total {
		resp.NextCursor = proto.String(encodeCursor(end))
	}
	return resp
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

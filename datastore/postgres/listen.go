package postgres

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/galaxy-io/latchkey/datastore"
)

var _ datastore.ChangeNotifier = (*Store)(nil)

const (
	// listenRetry is the first pause before reconnecting a dropped listener.
	// It doubles up to maxListenRetry until a connection lasts longer than
	// maxListenRetry. The reconnect test in tests/integration/postgres
	// mirrors it.
	listenRetry    = 250 * time.Millisecond
	maxListenRetry = 5 * time.Second
	// listenConnectTimeout bounds connecting and issuing LISTEN.
	listenConnectTimeout = 10 * time.Second
)

// Changes implements datastore.ChangeNotifier with LISTEN on the latchkey
// channel every write notifies. It holds one connection of its own, outside
// the pool, and closes it when ctx ends. A dropped connection is replaced,
// backing off from listenRetry to maxListenRetry until one lasts, and each
// new connection starts with a Resync. Notifications are read one at a time and each is
// called with before the next is read.
func (s *Store) Changes(ctx context.Context, each func(datastore.Notification)) {
	pause := listenRetry
	for {
		started := time.Now()
		err := s.listen(ctx, each)
		if ctx.Err() != nil {
			return
		}
		slog.WarnContext(ctx, "change listener disconnected, reconnecting", "error", err)
		// A connection that keeps dropping right after it listens backs
		// off like one that cannot connect, since each costs a resync.
		if time.Since(started) > maxListenRetry {
			pause = listenRetry
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		pause = min(2*pause, maxListenRetry)
	}
}

// listen connects, listens and reports notifications until the connection
// fails or ctx ends.
func (s *Store) listen(ctx context.Context, each func(datastore.Notification)) error {
	connectCtx, cancel := context.WithTimeout(ctx, listenConnectTimeout)
	defer cancel()
	conn, err := pgx.ConnectConfig(connectCtx, s.pool.Config().ConnConfig)
	if err != nil {
		return err
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = conn.Close(closeCtx)
	}()
	if _, err := conn.Exec(connectCtx, "LISTEN latchkey"); err != nil {
		return err
	}
	each(datastore.Notification{Resync: true})
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		if c, ok := parseNotification(n.Payload); ok {
			each(c)
		}
	}
}

// parseNotification reads a payload a write sends: '<tenant>:<revision>',
// or 'instance:<revision>' for the shared domains and kinds. Any role can
// notify the channel, so anything else is dropped.
func parseNotification(payload string) (datastore.Notification, bool) {
	scope, rev, ok := strings.Cut(payload, ":")
	if !ok {
		return datastore.Notification{}, false
	}
	revision, err := strconv.ParseUint(rev, 10, 64)
	if err != nil {
		return datastore.Notification{}, false
	}
	switch {
	case scope == "instance":
		return datastore.Notification{Revision: revision}, true
	case datastore.ValidTenantID(scope):
		return datastore.Notification{Tenant: scope, Revision: revision}, true
	}
	return datastore.Notification{}, false
}

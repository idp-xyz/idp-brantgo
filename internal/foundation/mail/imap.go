package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// DefaultReadTimeout bounds one session with the IMAP server.
const DefaultReadTimeout = 10 * time.Minute

// Reader reads a mail account over IMAP. It only looks: mailboxes are opened with EXAMINE and
// bodies fetched with BODY.PEEK, so nothing is marked, moved or deleted on the server.
type Reader struct {
	Endpoint    Endpoint
	Credentials Credentials
	// Timeout bounds one session; DefaultReadTimeout when zero.
	Timeout time.Duration
	// TLS is the client's TLS configuration, nil for the system's roots.
	TLS *tls.Config

	secureLoopback bool // tests: STARTTLS from a loopback server too
}

// Query asks for the messages of a mailbox after a known position.
type Query struct {
	Mailbox string
	// After returns the greatest UID the caller holds of the messages the mailbox numbers under
	// uidValidity, 0 for none. A server that numbered the mailbox anew has another UIDVALIDITY: every
	// message is new then, and the caller knows the ones it holds.
	After func(uidValidity uint32) (uint32, error)
	// Since is the first day asked for, by the day the server received a message.
	Since time.Time
	// Limit is the most messages of one call, in the order of their UIDs.
	Limit int
	// MaxBytes is the largest message fetched whole. Of a larger one only the header is fetched.
	MaxBytes int64
}

// Fetched is a message as the server holds it: its place, when the server received it
// (INTERNALDATE), its size and its bytes. HeaderOnly says the message is larger than asked for and
// Raw is its header.
type Fetched struct {
	UIDValidity uint32
	UID         uint32
	ReceivedAt  time.Time
	Size        int64
	Raw         []byte
	HeaderOnly  bool
}

// Fetch gives each new message of q to each, one after the other in the order of their UIDs. It
// ends at the first error of each.
func (r Reader) Fetch(ctx context.Context, q Query, each func(Fetched) error) error {
	s, err := r.open(ctx, q.Mailbox)
	if err != nil {
		return err
	}
	defer s.close()
	after, err := q.After(s.uidValidity)
	if err != nil {
		return err
	}
	if s.uidNext > 0 && after >= s.uidNext-1 {
		return nil
	}
	uids, err := s.search(&imap.SearchCriteria{UID: []imap.UIDSet{{{Start: imap.UID(after + 1)}}}, Since: q.Since}, after, q.Limit)
	if err != nil || len(uids) == 0 {
		return err
	}
	listed, err := s.client.Fetch(imap.UIDSetNum(uids...), &imap.FetchOptions{UID: true, InternalDate: true, RFC822Size: true}).Collect()
	if err != nil {
		return s.fail("list messages", err)
	}
	slices.SortFunc(listed, func(a, b *imapclient.FetchMessageBuffer) int { return int(int64(a.UID) - int64(b.UID)) })
	for _, m := range listed {
		f := Fetched{UIDValidity: s.uidValidity, UID: uint32(m.UID), ReceivedAt: m.InternalDate, Size: m.RFC822Size,
			HeaderOnly: m.RFC822Size > q.MaxBytes}
		if !f.HeaderOnly {
			if f.Raw, err = s.read(m.UID, imap.PartSpecifierNone, q.MaxBytes); err != nil {
				return err
			}
			// The size the server states may be wrong; what it sent is not.
			if n := int64(len(f.Raw)); n > q.MaxBytes {
				f.Size, f.HeaderOnly = max(f.Size, n), true
			} else {
				f.Size = n
			}
		}
		if f.HeaderOnly {
			if f.Raw, err = s.read(m.UID, imap.PartSpecifierHeader, DefaultLimits.HeaderBytes); err != nil {
				return err
			}
		}
		if f.Raw == nil {
			continue // deleted on the server since it was listed
		}
		if err = each(f); err != nil {
			return err
		}
	}
	return nil
}

// Find looks for the message with messageID in mailbox, where a provider keeps the copies of what
// it sent; nil when the mailbox holds none. The message is returned with its header only.
func (r Reader) Find(ctx context.Context, mailbox, messageID string) (*Fetched, error) {
	s, err := r.open(ctx, mailbox)
	if err != nil {
		return nil, err
	}
	defer s.close()
	uids, err := s.search(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Message-ID", Value: messageID}}}, 0, 20)
	if err != nil {
		return nil, err
	}
	for _, uid := range uids {
		raw, err := s.read(uid, imap.PartSpecifierHeader, DefaultLimits.HeaderBytes)
		if err != nil {
			return nil, err
		}
		// SEARCH HEADER matches a part of the value; the message is the one that states it whole.
		if ParseHeader(raw, DefaultLimits).MessageID != messageID {
			continue
		}
		l, err := s.client.Fetch(imap.UIDSetNum(uid), &imap.FetchOptions{UID: true, InternalDate: true}).Collect()
		if err != nil {
			return nil, s.fail("read message", err)
		}
		f := &Fetched{UIDValidity: s.uidValidity, UID: uint32(uid), Raw: raw, HeaderOnly: true}
		if len(l) > 0 {
			f.ReceivedAt = l[0].InternalDate
		}
		return f, nil
	}
	return nil, nil
}

// session is an authenticated connection with one mailbox opened for reading.
type session struct {
	reader      Reader
	client      *imapclient.Client
	uidValidity uint32
	uidNext     uint32
}

func (r Reader) open(ctx context.Context, mailbox string) (*session, error) {
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = DefaultReadTimeout
	}
	s := &session{reader: r}
	conn, err := r.Endpoint.dial(ctx, timeout, r.TLS, r.secureLoopback)
	if err != nil {
		return nil, s.fail("connect", err)
	}
	if conn.startTLS {
		s.client, err = imapclient.NewStartTLS(conn, &imapclient.Options{TLSConfig: conn.tls})
	} else {
		s.client = imapclient.New(conn, nil)
		err = s.client.WaitGreeting()
	}
	if err != nil {
		_ = conn.Close()
		return nil, s.fail("connect", err)
	}
	if err = s.client.Login(r.Credentials.user, r.Credentials.password).Wait(); err != nil {
		s.close()
		// The server's text may repeat what it was sent; its code says enough.
		var answer *imap.Error
		if errors.As(err, &answer) {
			return nil, fmt.Errorf("mail: log in: refused (%s %s)", answer.Type, answer.Code)
		}
		return nil, errors.New("mail: log in: the connection failed")
	}
	box, err := s.client.Select(mailbox, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		s.close()
		return nil, s.fail("open mailbox", err)
	}
	if box.UIDValidity == 0 {
		s.close()
		return nil, errors.New("mail: open mailbox: the server states no UIDVALIDITY")
	}
	s.uidValidity, s.uidNext = box.UIDValidity, uint32(box.UIDNext)
	return s, nil
}

func (s *session) close() { _ = s.client.Close() }

func (s *session) fail(step string, err error) error {
	return fmt.Errorf("mail: %s: %s", step, s.reader.Credentials.scrub(err.Error()))
}

// search returns the first limit UIDs above after that match c, in ascending order.
func (s *session) search(c *imap.SearchCriteria, after uint32, limit int) ([]imap.UID, error) {
	data, err := s.client.UIDSearch(c, nil).Wait()
	if err != nil {
		return nil, s.fail("search", err)
	}
	set, _ := data.All.(imap.UIDSet)
	var uids []imap.UID
	for _, r := range set {
		// A range is walked, never expanded: the server states its ends. "n:*" also matches the last
		// message when it is older than n.
		for n, uid := 0, uint64(max(r.Start, imap.UID(after)+1)); n < limit && uid <= uint64(r.Stop); n, uid = n+1, uid+1 {
			uids = append(uids, imap.UID(uid))
		}
	}
	slices.Sort(uids)
	uids = slices.Compact(uids)
	return uids[:min(limit, len(uids))], nil
}

// read returns the bytes of part of the message uid, at most limit and one more; nil when the
// message is gone.
func (s *session) read(uid imap.UID, part imap.PartSpecifier, limit int64) ([]byte, error) {
	cmd := s.client.Fetch(imap.UIDSetNum(uid), &imap.FetchOptions{UID: true,
		BodySection: []*imap.FetchItemBodySection{{Specifier: part, Peek: true}}})
	var raw []byte
	var err error
	for m := cmd.Next(); m != nil; m = cmd.Next() {
		if raw == nil {
			raw = []byte{} // the message is there, even if it holds nothing
		}
		for item := m.Next(); item != nil; item = m.Next() {
			if b, ok := item.(imapclient.FetchItemDataBodySection); ok && b.Literal != nil && len(raw) == 0 && err == nil {
				raw, err = io.ReadAll(io.LimitReader(b.Literal, limit+1))
			}
		}
	}
	if err = errors.Join(err, cmd.Close()); err != nil {
		return nil, s.fail("read message", err)
	}
	return raw, nil
}

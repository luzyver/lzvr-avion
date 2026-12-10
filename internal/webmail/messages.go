package webmail

import (
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// maxOpen is the largest message the panel loads into memory to show or download.
const maxOpen = 40 << 20

type Addr struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// Summary is one row of a message list.
type Summary struct {
	UID           uint32    `json:"uid"`
	Subject       string    `json:"subject"`
	From          []Addr    `json:"from"`
	To            []Addr    `json:"to"`
	Date          time.Time `json:"date"`
	Size          int64     `json:"size"`
	Seen          bool      `json:"seen"`
	Flagged       bool      `json:"flagged"`
	Answered      bool      `json:"answered"`
	HasAttachment bool      `json:"hasAttachment"`
}

// Page is one page of a folder, newest first.
type Page struct {
	Messages []Summary `json:"messages"`
	Total    int       `json:"total"`
}

var summaryItems = &imap.FetchOptions{
	Envelope: true, Flags: true, UID: true, InternalDate: true, RFC822Size: true,
	BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
}

// List returns page (from 1) of folder. With a query it lists the messages whose
// headers or text contain it.
func (a *Account) List(folder string, page, size int, query string) (Page, error) {
	return a.ListFiltered(folder, page, size, query, "")
}

// ListFiltered applies the folder filter before paginating search results.
func (a *Account) ListFiltered(folder string, page, size int, query, filter string) (Page, error) {
	criteria := &imap.SearchCriteria{}
	if query != "" {
		criteria.Text = []string{query}
	}
	switch filter {
	case "unread":
		criteria.NotFlag = []imap.Flag{imap.FlagSeen}
	case "starred":
		criteria.Flag = []imap.Flag{imap.FlagFlagged}
	case "":
	default:
		return Page{}, Invalid("Unknown message filter")
	}

	out := Page{Messages: []Summary{}}
	err := a.do(func(c *imapclient.Client) error {
		out = Page{Messages: []Summary{}}
		if err := a.sel(c, folder, true); err != nil {
			return err
		}
		var set imap.NumSet
		if query == "" && filter == "" {
			out.Total = int(a.total)
			stop := out.Total - (page-1)*size
			if stop < 1 {
				return nil
			}
			var seq imap.SeqSet
			seq.AddRange(uint32(max(1, stop-size+1)), uint32(stop))
			set = seq
		} else {
			found, err := c.UIDSearch(criteria, nil).Wait()
			if err != nil {
				return err
			}
			uids := found.AllUIDs()
			slices.Sort(uids)
			slices.Reverse(uids)
			out.Total = len(uids)
			from := (page - 1) * size
			if from >= len(uids) {
				return nil
			}
			set = imap.UIDSetNum(uids[from:min(len(uids), from+size)]...)
		}
		msgs, err := c.Fetch(set, summaryItems).Collect()
		if err != nil {
			return err
		}
		slices.SortFunc(msgs, func(x, y *imapclient.FetchMessageBuffer) int { return int(y.UID) - int(x.UID) })
		for _, m := range msgs {
			out.Messages = append(out.Messages, summary(m))
		}
		return nil
	})
	return out, err
}

func summary(m *imapclient.FetchMessageBuffer) Summary {
	s := Summary{
		UID: uint32(m.UID), Date: m.InternalDate, Size: m.RFC822Size,
		Seen:     slices.Contains(m.Flags, imap.FlagSeen),
		Flagged:  slices.Contains(m.Flags, imap.FlagFlagged),
		Answered: slices.Contains(m.Flags, imap.FlagAnswered),
		From:     []Addr{}, To: []Addr{},
	}
	if e := m.Envelope; e != nil {
		s.Subject = e.Subject
		s.From, s.To = addrs(e.From), addrs(e.To)
		if !e.Date.IsZero() {
			s.Date = e.Date
		}
	}
	if m.BodyStructure != nil {
		m.BodyStructure.Walk(func(_ []int, part imap.BodyStructure) bool {
			if sp, ok := part.(*imap.BodyStructureSinglePart); ok {
				d := sp.Disposition()
				if (d != nil && strings.EqualFold(d.Value, "attachment")) ||
					(sp.Filename() != "" && !strings.EqualFold(sp.Type, "text") && sp.ID == "") {
					s.HasAttachment = true
				}
			}
			return !s.HasAttachment
		})
	}
	return s
}

func addrs(list []imap.Address) []Addr {
	out := make([]Addr, 0, len(list))
	for _, x := range list {
		if x.Host == "" { // a group marker, not an address
			continue
		}
		out = append(out, Addr{Name: x.Name, Email: x.Addr()})
	}
	return out
}

// Raw is the message as it sits in the mailbox. It does not mark it read.
func (a *Account) Raw(folder string, uid uint32) ([]byte, error) {
	var raw []byte
	err := a.do(func(c *imapclient.Client) (err error) {
		raw, _, err = a.fetch(c, folder, uid)
		return err
	})
	return raw, err
}

func (a *Account) fetch(c *imapclient.Client, folder string, uid uint32) ([]byte, *imapclient.FetchMessageBuffer, error) {
	if err := a.sel(c, folder, false); err != nil {
		return nil, nil, err
	}
	set := imap.UIDSetNum(imap.UID(uid))
	head, err := c.Fetch(set, &imap.FetchOptions{UID: true, Flags: true, InternalDate: true, RFC822Size: true}).Collect()
	if err != nil {
		return nil, nil, err
	}
	if len(head) == 0 {
		return nil, nil, ErrNotFound
	}
	if head[0].RFC822Size > maxOpen {
		return nil, nil, ErrTooLarge
	}
	section := &imap.FetchItemBodySection{Peek: true}
	body, err := c.Fetch(set, &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{section}}).Collect()
	if err != nil {
		return nil, nil, err
	}
	if len(body) == 0 {
		return nil, nil, ErrNotFound
	}
	raw := body[0].FindBodySection(section)
	if raw == nil {
		return nil, nil, ErrNotFound
	}
	return raw, head[0], nil
}

// open fetches and parses a message, or reuses the one opened last.
func (a *Account) open(c *imapclient.Client, folder string, uid uint32) (*parsed, error) {
	if p := a.last; p != nil && p.folder == folder && p.uid == uid {
		return p, nil
	}
	raw, head, err := a.fetch(c, folder, uid)
	if err != nil {
		return nil, err
	}
	p := parse(raw)
	p.folder, p.uid = folder, uid
	p.msg.UID, p.msg.Size = uid, head.RFC822Size
	if p.msg.Date.IsZero() {
		p.msg.Date = head.InternalDate
	}
	p.msg.Seen = slices.Contains(head.Flags, imap.FlagSeen)
	p.msg.Flagged = slices.Contains(head.Flags, imap.FlagFlagged)
	p.msg.Answered = slices.Contains(head.Flags, imap.FlagAnswered)
	a.last = p
	return p, nil
}

// Get opens a message for reading and marks it read.
func (a *Account) Get(folder string, uid uint32) (Message, error) {
	var out Message
	err := a.do(func(c *imapclient.Client) error {
		p, err := a.open(c, folder, uid)
		if err != nil {
			return err
		}
		if !p.msg.Seen {
			if err := a.store(c, []uint32{uid}, imap.StoreFlagsAdd, imap.FlagSeen); err != nil {
				return err
			}
			p.msg.Seen = true
		}
		out = p.msg
		return nil
	})
	return out, err
}

// HTML is the cleaned HTML body of a message, as a fragment. remote says whether it
// asks for pictures from the internet.
func (a *Account) HTML(folder string, uid uint32) (html string, err error) {
	err = a.do(func(c *imapclient.Client) error {
		p, err := a.open(c, folder, uid)
		if err != nil {
			return err
		}
		html = p.html
		return nil
	})
	return html, err
}

// Part is one attachment or embedded picture of a message.
type Part struct {
	Name string
	Type string
	Data []byte
}

// Files reads selected parts directly from the IMAP literal into the remaining
// compose budget, without materializing the source message or its other files.
func (a *Account) Files(folder string, uid uint32, ids []int, budget int64) ([]File, error) {
	var files []File
	err := a.do(func(c *imapclient.Client) error {
		if err := a.sel(c, folder, false); err != nil {
			return err
		}
		section := &imap.FetchItemBodySection{Peek: true}
		cmd := c.Fetch(imap.UIDSetNum(imap.UID(uid)), &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{section}})
		var readErr error = ErrNotFound
		for msg := cmd.Next(); msg != nil; msg = cmd.Next() {
			for item := msg.Next(); item != nil; item = msg.Next() {
				body, ok := item.(imapclient.FetchItemDataBodySection)
				if !ok || body.Literal == nil || !body.MatchCommand(section) {
					continue
				}
				if body.Literal.Size() > maxOpen {
					readErr = ErrTooLarge
					continue
				}
				files, readErr = selectedFiles(body.Literal, ids, budget)
			}
		}
		if err := cmd.Close(); err != nil {
			return err
		}
		return readErr
	})
	return files, err
}

// Part returns the attachment with that id, or the embedded picture with that
// Content-ID when cid is set.
func (a *Account) Part(folder string, uid uint32, id int, cid string) (Part, error) {
	var out Part
	err := a.do(func(c *imapclient.Client) error {
		p, err := a.open(c, folder, uid)
		if err != nil {
			return err
		}
		for _, x := range p.parts {
			if (cid != "" && x.cid == cid) || (cid == "" && x.id == id) {
				out = Part{Name: x.name, Type: x.mime, Data: x.data}
				return nil
			}
		}
		return ErrNotFound
	})
	return out, err
}

func (a *Account) store(c *imapclient.Client, uids []uint32, op imap.StoreFlagsOp, flags ...imap.Flag) error {
	if a.last != nil && slices.Contains(uids, a.last.uid) {
		a.last = nil
	}
	return c.Store(uidSet(uids), &imap.StoreFlags{Op: op, Silent: true, Flags: flags}, nil).Close()
}

func uidSet(uids []uint32) imap.UIDSet {
	var set imap.UIDSet
	for _, u := range uids {
		set.AddNum(imap.UID(u))
	}
	return set
}

// SetFlags marks messages read or unread, starred or not, answered.
func (a *Account) SetFlags(folder string, uids []uint32, flag string, on bool) error {
	f, ok := map[string]imap.Flag{"seen": imap.FlagSeen, "flagged": imap.FlagFlagged, "answered": imap.FlagAnswered}[flag]
	if !ok {
		return Invalid("unknown message flag")
	}
	if len(uids) == 0 {
		return nil
	}
	return a.do(func(c *imapclient.Client) error {
		if err := a.sel(c, folder, false); err != nil {
			return err
		}
		op := imap.StoreFlagsAdd
		if !on {
			op = imap.StoreFlagsDel
		}
		return a.store(c, uids, op, f)
	})
}

// Move moves messages to another folder.
func (a *Account) Move(folder string, uids []uint32, to string) error {
	if len(uids) == 0 || folder == to {
		return nil
	}
	return a.do(func(c *imapclient.Client) error {
		if err := a.sel(c, folder, false); err != nil {
			return err
		}
		a.last = nil
		return moveSelected(c, uids, to)
	})
}

func moveSelected(c *imapclient.Client, uids []uint32, to string) error {
	if !c.Caps().Has(imap.CapMove) && !c.Caps().Has(imap.CapUIDPlus) {
		return Invalid("the server cannot move individual messages")
	}
	_, err := c.Move(uidSet(uids), to).Wait()
	return err
}

// Delete moves messages to the trash; what already is in the trash is removed for good.
func (a *Account) Delete(folder string, uids []uint32) error {
	if len(uids) == 0 {
		return nil
	}
	return a.do(func(c *imapclient.Client) error {
		trash, err := a.role(RoleTrash)
		if err != nil && err != ErrNotFound {
			return err
		}
		if err := a.sel(c, folder, false); err != nil {
			return err
		}
		a.last = nil
		if trash != "" && trash != folder {
			return moveSelected(c, uids, trash)
		}
		return a.expunge(c, uids)
	})
}

func (a *Account) expunge(c *imapclient.Client, uids []uint32) error {
	if !c.Caps().Has(imap.CapUIDPlus) && !c.Caps().Has(imap.CapIMAP4rev2) {
		return Invalid("the server cannot delete individual messages (UIDPLUS)")
	}
	if err := a.store(c, uids, imap.StoreFlagsAdd, imap.FlagDeleted); err != nil {
		return err
	}
	return c.UIDExpunge(uidSet(uids)).Close()
}

// Empty removes every message from the trash or the junk folder for good.
func (a *Account) Empty(folder string) error {
	return a.do(func(c *imapclient.Client) error {
		list, err := a.folders(false)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(list, func(f Folder) bool { return f.Name == folder })
		if i < 0 {
			return ErrNotFound
		}
		if list[i].Role != RoleTrash && list[i].Role != RoleJunk {
			return Invalid("only Trash and Junk can be emptied")
		}
		if err := a.sel(c, folder, true); err != nil {
			return err
		}
		a.last = nil
		if a.total == 0 {
			return nil
		}
		var all imap.SeqSet
		all.AddRange(1, a.total)
		if err := c.Store(all, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
			return err
		}
		return c.Expunge().Close()
	})
}

// Save puts a message into the folder that plays role (sent or drafts) and returns
// its UID there, or 0 when the server does not tell.
func (a *Account) Save(role string, raw []byte, flags ...imap.Flag) (folder string, uid uint32, err error) {
	err = a.do(func(c *imapclient.Client) error {
		name, err := a.role(role)
		if err != nil {
			return err
		}
		folder = name
		cmd := c.Append(name, int64(len(raw)), &imap.AppendOptions{Flags: flags, Time: time.Now()})
		if _, err := cmd.Write(raw); err != nil {
			cmd.Close()
			return err
		}
		if err := cmd.Close(); err != nil {
			return err
		}
		data, err := cmd.Wait()
		if err != nil {
			return err
		}
		uid = uint32(data.UID)
		return nil
	})
	return folder, uid, err
}

// Remove deletes messages for good, without the stop in the trash; used for a draft
// that was sent or saved anew.
func (a *Account) Remove(folder string, uids []uint32) error {
	if len(uids) == 0 {
		return nil
	}
	return a.do(func(c *imapclient.Client) error {
		if err := a.sel(c, folder, false); err != nil {
			return err
		}
		return a.expunge(c, uids)
	})
}

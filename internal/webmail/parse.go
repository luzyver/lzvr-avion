package webmail

import (
	"bufio"
	"bytes"
	"fmt"
	"html"
	"io"
	"mime"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset" // decode bodies that are not UTF-8
	"github.com/emersion/go-message/mail"
	"github.com/microcosm-cc/bluemonday"
)

// Attachment describes a file carried by a message; the bytes are fetched by ID.
type Attachment struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	Size int    `json:"size"`
}

// Message is an opened message. The HTML body is not in here: it is served on its own,
// for a sandboxed frame.
type Message struct {
	Summary
	Cc           []Addr       `json:"cc"`
	Bcc          []Addr       `json:"bcc"`
	ReplyTo      []Addr       `json:"replyTo"`
	MessageID    string       `json:"messageId"`
	InReplyTo    string       `json:"inReplyTo"`
	References   []string     `json:"references"`
	Text         string       `json:"text"`
	HasHTML      bool         `json:"hasHtml"`
	RemoteImages bool         `json:"remoteImages"` // the HTML asks for pictures from the internet
	Attachments  []Attachment `json:"attachments"`
	Answers      *Ref         `json:"answers,omitempty"` // a saved reply: the message it answers
}

// Ref points at one message of the mailbox.
type Ref struct {
	Folder string `json:"folder"`
	UID    uint32 `json:"uid"`
}

// answersHeader is written into saved drafts only, so that a reply reopened from
// Drafts still marks its original answered once it is sent.
const answersHeader = "X-Avion-Answers"

type part struct {
	id   int
	name string
	mime string
	cid  string // set for a picture the HTML body embeds
	data []byte
}

type parsed struct {
	folder string
	uid    uint32
	msg    Message
	html   string
	parts  []part
}

// parse reads a raw message. It never fails: what cannot be read is left out.
func parse(raw []byte) *parsed {
	p := &parsed{}
	m := &p.msg
	m.From, m.To, m.Cc, m.Bcc, m.ReplyTo = []Addr{}, []Addr{}, []Addr{}, []Addr{}, []Addr{}
	m.References, m.Attachments = []string{}, []Attachment{}

	e, err := message.Read(bytes.NewReader(raw))
	if e == nil || (err != nil && !message.IsUnknownCharset(err) && !message.IsUnknownEncoding(err)) {
		m.Text = string(bytes.ToValidUTF8(raw, []byte("?")))
		return p
	}
	h := mail.Header{Header: e.Header}
	m.Subject, _ = h.Subject()
	m.Date, _ = h.Date()
	m.From, m.To, m.Cc = headerAddrs(h, "From"), headerAddrs(h, "To"), headerAddrs(h, "Cc")
	m.Bcc, m.ReplyTo = headerAddrs(h, "Bcc"), headerAddrs(h, "Reply-To")
	m.MessageID, _ = h.MessageID()
	if ids, _ := h.MsgIDList("In-Reply-To"); len(ids) > 0 {
		m.InReplyTo = ids[0]
	}
	if ids, _ := h.MsgIDList("References"); ids != nil {
		m.References = ids
	}
	if v, err := h.Text(answersHeader); err == nil && v != "" {
		if n, folder, ok := strings.Cut(strings.TrimSpace(v), " "); ok && folder != "" {
			if uid, err := strconv.ParseUint(n, 10, 32); err == nil && uid != 0 {
				m.Answers = &Ref{Folder: folder, UID: uint32(uid)}
			}
		}
	}

	var rawHTML string
	_ = walkParts(e, func(kind string, x part, body io.Reader) error {
		data, err := io.ReadAll(body)
		switch kind {
		case "text/plain":
			m.Text = strings.ReplaceAll(string(bytes.ToValidUTF8(data, []byte("?"))), "\r\n", "\n")
		case "text/html":
			rawHTML = string(data)
		default:
			x.data = data
			p.parts = append(p.parts, x)
		}
		return err
	})
	if rawHTML != "" {
		p.html = cleanHTML(rawHTML)
		m.HasHTML = true
		m.RemoteImages = remoteRe.MatchString(p.html)
		if strings.TrimSpace(m.Text) == "" {
			m.Text = htmlText(rawHTML)
		}
	}
	for _, x := range p.parts {
		// A picture the body shows is not listed as a file, unless nothing shows it.
		if x.cid != "" && strings.Contains(p.html, "cid:"+x.cid) {
			continue
		}
		m.Attachments = append(m.Attachments, Attachment{ID: x.id, Name: x.name, Type: x.mime, Size: len(x.data)})
		m.HasAttachment = true
	}
	return p
}

func headerAddrs(h mail.Header, key string) []Addr {
	out := []Addr{}
	list, _ := h.AddressList(key)
	for _, x := range list {
		out = append(out, Addr{Name: x.Name, Email: x.Address})
	}
	return out
}

// walkParts assigns the same IDs when displaying a message and when streaming
// selected files into a draft. Only the first nonempty plain/HTML body is text.
func walkParts(root *message.Entity, visit func(string, part, io.Reader) error) error {
	bodies := map[string]bool{}
	id := 0
	var walk func(*message.Entity, int) error
	walk = func(e *message.Entity, depth int) error {
		if mr := e.MultipartReader(); mr != nil && depth < 12 {
			for {
				child, err := mr.NextPart()
				if err == io.EOF {
					return nil
				}
				if child == nil || (err != nil && !message.IsUnknownCharset(err) && !message.IsUnknownEncoding(err)) {
					return err
				}
				if err := walk(child, depth+1); err != nil {
					return err
				}
			}
		}
		ctype, params, _ := e.Header.ContentType()
		disp, dparams, _ := e.Header.ContentDisposition()
		name := dparams["filename"]
		if name == "" {
			name = params["name"]
		}
		if disp != "attachment" && name == "" && (ctype == "text/plain" || ctype == "text/html") && !bodies[ctype] {
			reader := bufio.NewReader(e.Body)
			first, _ := reader.Peek(1)
			bodies[ctype] = len(first) > 0
			return visit(ctype, part{}, reader)
		}
		id++
		x := part{id: id, name: name, mime: ctype}
		if x.name == "" {
			x.name = fmt.Sprintf("attachment-%d%s", id, extension(ctype))
		}
		if cid := strings.Trim(e.Header.Get("Content-Id"), "<> "); cid != "" && strings.HasPrefix(ctype, "image/") && disp != "attachment" {
			x.cid = cid
		}
		return visit("", x, e.Body)
	}
	return walk(root, 0)
}

func selectedFiles(r io.Reader, ids []int, budget int64) ([]File, error) {
	root, err := message.Read(r)
	if root == nil || (err != nil && !message.IsUnknownCharset(err) && !message.IsUnknownEncoding(err)) {
		return nil, ErrNotFound
	}
	positions := make(map[int]int, len(ids))
	for i, id := range ids {
		positions[id] = i
	}
	files := make([]File, len(ids))
	err = walkParts(root, func(kind string, x part, body io.Reader) error {
		i, ok := positions[x.id]
		if kind != "" || !ok {
			return nil
		}
		data, err := io.ReadAll(io.LimitReader(body, budget+1))
		if err != nil {
			return err
		}
		if int64(len(data)) > budget {
			return ErrTooLarge
		}
		budget -= int64(len(data))
		files[i] = File{Name: x.name, Type: x.mime, Data: data}
		delete(positions, x.id)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(positions) > 0 {
		return nil, ErrNotFound
	}
	return files, nil
}

func extension(ctype string) string {
	if ctype == "message/rfc822" {
		return ".eml"
	}
	if exts, _ := mime.ExtensionsByType(ctype); len(exts) > 0 {
		return exts[0]
	}
	return ""
}

var (
	policy = sync.OnceValue(func() *bluemonday.Policy {
		p := bluemonday.UGCPolicy()
		p.AllowURLSchemes("http", "https", "mailto", "cid")
		p.AllowRelativeURLs(false)
		p.AddTargetBlankToFullyQualifiedLinks(true)
		p.RequireNoReferrerOnLinks(true)
		// Mail is laid out with tables and inline styles. The frame it is shown in runs
		// no script and loads nothing but pictures, so styles can only change its looks.
		p.AllowAttrs("style", "class", "align", "valign", "bgcolor", "width", "height", "dir").Globally()
		p.AllowAttrs("border", "cellpadding", "cellspacing").OnElements("table")
		p.AllowAttrs("colspan", "rowspan").OnElements("td", "th")
		p.AllowElements("center", "font", "span", "div", "u")
		p.AllowAttrs("color", "face", "size").OnElements("font")
		return p
	})
	// outgoing is for what the compose editor produced: plain formatting only.
	outgoing = sync.OnceValue(func() *bluemonday.Policy {
		p := bluemonday.UGCPolicy()
		p.AllowURLSchemes("http", "https", "mailto")
		p.AllowRelativeURLs(false)
		p.AllowElements("u", "span", "div")
		return p
	})
	strip = sync.OnceValue(bluemonday.StrictPolicy)

	remoteRe = regexp.MustCompile(`(?i)(src|background)="https?:|url\(\s*['"]?https?:`)
	cidRe    = regexp.MustCompile(`(?i)(src|background)="cid:([^"]+)"`)
	breakRe  = regexp.MustCompile(`(?i)<(br|/p|/div|/tr|/h[1-6]|/li|/blockquote)\b[^>]*>`)
	blankRe  = regexp.MustCompile(`\n{3,}`)
	spaceRe  = regexp.MustCompile(`[ \t]+`)
)

func cleanHTML(raw string) string { return policy().Sanitize(raw) }

// CleanOutgoing is the HTML the compose editor sent, reduced to plain formatting.
func CleanOutgoing(raw string) string { return outgoing().Sanitize(raw) }

// EmbedCID points the pictures a message embeds at the URL that serves them.
func EmbedCID(fragment string, url func(cid string) string) string {
	return cidRe.ReplaceAllStringFunc(fragment, func(m string) string {
		sub := cidRe.FindStringSubmatch(m)
		return sub[1] + `="` + html.EscapeString(url(html.UnescapeString(sub[2]))) + `"`
	})
}

// htmlText is a readable plain-text version of an HTML body.
func htmlText(raw string) string {
	s := breakRe.ReplaceAllString(raw, "$0\n")
	s = html.UnescapeString(strip().Sanitize(s))
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, " ", " ")
	s = spaceRe.ReplaceAllString(s, " ")
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return strings.TrimSpace(blankRe.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}

// HTMLText is the plain-text alternative for an HTML body the owner wrote.
func HTMLText(raw string) string { return htmlText(raw) }

import { when } from './format';
import type { Addr, Draft, Folder, MailPrefs, Message, MsgRef } from './types';

const roleNames: Record<string, string> = {
	inbox: 'Inbox',
	drafts: 'Drafts',
	sent: 'Sent',
	junk: 'Spam',
	trash: 'Trash',
	archive: 'Archive'
};

// folderName is what a folder is called on screen; the server's own name (INBOX,
// Junk) only shows for folders the owner made.
export const folderName = (f: Pick<Folder, 'name' | 'role'>) => roleNames[f.role] ?? f.name;

export const refQuery = (ref: MsgRef) => `folder=${encodeURIComponent(ref.folder)}&uid=${ref.uid}`;
export const partURL = (ref: MsgRef, id: number) => `/api/mail/message/part?${refQuery(ref)}&id=${id}`;
export const rawURL = (ref: MsgRef) => `/api/mail/message/raw?${refQuery(ref)}`;
export const htmlURL = (ref: MsgRef, images: boolean) =>
	`/api/mail/message/html?${refQuery(ref)}${images ? '&images=1' : ''}`;

// who names a correspondent in a list row.
export const who = (list: Addr[]) =>
	list.map((a) => a.name || a.email).join(', ') || '(no address)';

// A display name with a comma or bracket in it must be quoted to survive the address parser.
const one = (a: Addr) =>
	a.name ? `${/[,;<>@"()]/.test(a.name) ? `"${a.name.replace(/["\\]/g, '')}"` : a.name} <${a.email}>` : a.email;

// addrLine writes addresses the way the To field takes them.
export const addrLine = (list: Addr[]) => list.map(one).join(', ');

export const escapeHTML = (s: string) =>
	s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

const lines = (text: string) => escapeHTML(text).replace(/\r?\n/g, '<br>');

function signature(prefs: MailPrefs): string {
	return prefs.signature ? `<br><br><div>-- <br>${lines(prefs.signature)}</div>` : '';
}

const subjectWith = (prefix: string, subject: string) =>
	new RegExp(`^${prefix}:`, 'i').test(subject.trim()) ? subject : `${prefix}: ${subject}`;

export function blank(prefs: MailPrefs, to = ''): Draft {
	return { to, cc: '', bcc: '', subject: '', html: signature(prefs) };
}

// The original is quoted as plain text: its HTML never enters the editor.
export function reply(msg: Message, ref: MsgRef, me: string, prefs: MailPrefs, all: boolean): Draft {
	const mine = (a: Addr) => a.email.toLowerCase() === me.toLowerCase();
	const back = msg.replyTo.length ? msg.replyTo : msg.from;
	// Answering my own sent message goes to the people it went to.
	const to = back.every(mine) ? msg.to : back;
	const seen = new Set(to.map((a) => a.email.toLowerCase()));
	const others = (list: Addr[]) =>
		list.filter((a) => !mine(a) && !seen.has(a.email.toLowerCase()) && seen.add(a.email.toLowerCase()));
	const cc = all ? [...others(msg.to), ...others(msg.cc)] : [];
	return {
		to: addrLine(to),
		cc: addrLine(cc),
		bcc: '',
		subject: subjectWith('Re', msg.subject),
		html:
			`<br><br><div>On ${when(msg.date)}, ${escapeHTML(who(msg.from))} wrote:</div>` +
			`<blockquote>${lines(msg.text)}</blockquote>` +
			signature(prefs),
		inReplyTo: msg.messageId,
		references: msg.messageId ? [...msg.references, msg.messageId].slice(-20) : [],
		answered: ref
	};
}

export function forward(msg: Message, ref: MsgRef, prefs: MailPrefs): Draft {
	const head = [
		'---------- Forwarded message ----------',
		`From: ${addrLine(msg.from)}`,
		`Date: ${when(msg.date)}`,
		`Subject: ${msg.subject}`,
		`To: ${addrLine(msg.to)}`,
		...(msg.cc.length ? [`Cc: ${addrLine(msg.cc)}`] : [])
	];
	return {
		to: '',
		cc: '',
		bcc: '',
		subject: subjectWith('Fwd', msg.subject),
		html: `<br><br><div>${head.map(escapeHTML).join('<br>')}</div><br><div>${lines(msg.text)}</div>` + signature(prefs),
		keep: msg.attachments.length ? { ref, files: msg.attachments } : undefined
	};
}

// edit reopens a saved draft; html is its body as the server cleaned it.
export function edit(msg: Message, ref: MsgRef, html: string): Draft {
	return {
		to: addrLine(msg.to),
		cc: addrLine(msg.cc),
		bcc: addrLine(msg.bcc),
		subject: msg.subject,
		html: html || lines(msg.text),
		inReplyTo: msg.inReplyTo || undefined,
		references: msg.references,
		draft: ref,
		// A saved reply remembers what it answers, so sending it still marks the original.
		answered: (msg as Message & { answers?: MsgRef }).answers,
		keep: msg.attachments.length ? { ref, files: msg.attachments } : undefined
	};
}

// splitAddrs cuts what was typed in a To, Cc or Bcc field into single addresses; a
// comma inside a quoted name or a comment, such as "(Alice, Sales)", does not cut.
export function splitAddrs(field: string): string[] {
	const out: string[] = [];
	let quoted = false;
	let depth = 0; // inside how many parentheses (comments nest)
	let start = 0;
	const s = field.replace(/;/g, ',');
	for (let i = 0; i < s.length; i++) {
		const c = s[i];
		if (c === '\\') i++; // an escaped character is just text
		else if (c === '"' && !depth) quoted = !quoted;
		else if (quoted) continue;
		else if (c === '(') depth++;
		else if (c === ')' && depth) depth--;
		else if (c === ',' && !depth) {
			out.push(s.slice(start, i));
			start = i + 1;
		}
	}
	out.push(s.slice(start));
	return out.map((x) => x.trim()).filter(Boolean);
}

// stripComments drops the (comments) outside quoted text: they are not part of an address.
function stripComments(s: string): string {
	let out = '';
	let quoted = false;
	let depth = 0;
	for (let i = 0; i < s.length; i++) {
		const c = s[i];
		if (c === '\\') {
			if (!depth) out += s.slice(i, i + 2);
			i++;
			continue;
		}
		if (c === '"' && !depth) quoted = !quoted;
		else if (!quoted && c === '(') {
			depth++;
			continue;
		} else if (!quoted && c === ')' && depth) {
			depth--;
			continue;
		}
		if (!depth) out += c;
	}
	return out;
}

// badAddr is the first address in field that is clearly not an email address, or ''.
// It only catches the obvious (no @, nothing before or after it, spaces inside the
// address): the server parses the full RFC 5322 syntax, such as quoted names and
// comments ("alice@example.com (Alice)"), and has the final word.
export function badAddr(field: string): string {
	for (const piece of splitAddrs(field)) {
		const bare = stripComments(piece);
		const bracket = bare.match(/<([^<>]*)>\s*$/);
		const email = (bracket ? bracket[1] : bare).trim();
		if (email.startsWith('"')) continue; // a quoted local part: leave it to the server
		if (!/^[^\s@]+@[^\s@]+$/.test(email)) return piece;
	}
	return '';
}

// sendErrText makes the server's address errors (older servers wrote them raw) readable.
export function sendErrText(text: string): string {
	const raw = text.match(/^could not parse email address: (.*)$/is);
	if (raw) {
		const bad = badAddr(raw[1]);
		return bad
			? `“${bad}” is not a valid email address. Use the form name@example.com.`
			: 'One of the email addresses is not valid. Use the form name@example.com.';
	}
	const partial = text.match(/^incomplete email address: (.*)$/is);
	if (partial) return `“${partial[1]}” is not a complete email address. Use the form name@example.com.`;
	return text;
}

// ---- a message kept in the browser while its session is gone ----

const backupKey = (mailbox: string) => 'avion.unsent.' + mailbox.toLowerCase();

export type Backup = Draft & { savedAt: number };

// A copy kept in this tab as well: signing in again does not reload the page, so the
// letter survives even when storage is full or switched off (but not a reload).
const inTab = new Map<string, Backup>();

// keepBackup reports whether the browser stored the letter so it survives a reload
// (storage can be full or off); either way this tab keeps a copy.
export function keepBackup(mailbox: string, d: Draft): boolean {
	if (!mailbox) return false;
	// A plain copy: the form's lists are live state that keeps changing.
	const b: Backup = JSON.parse(JSON.stringify({ ...d, savedAt: Date.now() }));
	inTab.set(backupKey(mailbox), b);
	try {
		localStorage.setItem(backupKey(mailbox), JSON.stringify(b));
		return true;
	} catch {
		return false;
	}
}

export function readBackup(mailbox: string): Backup | null {
	if (!mailbox) return null;
	const mem = inTab.get(backupKey(mailbox));
	if (mem) return mem;
	try {
		const raw = localStorage.getItem(backupKey(mailbox));
		const d = raw ? (JSON.parse(raw) as Backup) : null;
		return d && typeof d.html === 'string' && typeof d.to === 'string' ? d : null;
	} catch {
		return null;
	}
}

export function dropBackup(mailbox: string) {
	if (!mailbox) return;
	inTab.delete(backupKey(mailbox));
	try {
		localStorage.removeItem(backupKey(mailbox));
	} catch {
		// storage switched off: there is nothing to remove
	}
}

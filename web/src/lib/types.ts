export type Session = {
	user: { id: number; username: string } | null;
	// A mailbox owner signed in to read mail. Set together with user only for a mailbox
	// that is an admin too: its owner signed in once and has both halves.
	mailbox: { email: string; name: string } | null;
	webmail: boolean;
	maxMessage: number;
	mailHost?: string;
	demo: boolean;
	minPassword: number;
};

export type Check = { key: string; label: string; state: 'ok' | 'bad' | 'unknown'; text: string };
export type Status = { checks: Check[]; domain: string; at: string };

export type Domain = { id: number; name: string; mailboxes: number; aliases: number };
// usage is bytes on disk, or null when the server could not measure it.
export type Mailbox = { id: number; domainId: number; email: string; active: boolean; usage: number | null };
export type Alias = { id: number; domainId: number; source: string; destination: string };
export type Admin = { id: number; username: string; createdAt: string };
export type AuditEntry = {
	id: number;
	at: string;
	actor: string;
	action: string;
	target: string;
	detail: string;
	ip: string;
};
export type MailboxDetail = { mailbox: Omit<Mailbox, 'usage'>; aliases: Alias[]; history: AuditEntry[] };

// ---- webmail ----

export type Role = 'inbox' | 'drafts' | 'sent' | 'junk' | 'trash' | 'archive' | '';
export type Folder = { name: string; role: Role; total: number; unseen: number };
export type Addr = { name: string; email: string };
export type Summary = {
	uid: number;
	subject: string;
	from: Addr[];
	to: Addr[];
	date: string;
	size: number;
	seen: boolean;
	flagged: boolean;
	answered: boolean;
	hasAttachment: boolean;
};
export type Attachment = { id: number; name: string; type: string; size: number };
export type Message = Summary & {
	cc: Addr[];
	bcc: Addr[];
	replyTo: Addr[];
	messageId: string;
	inReplyTo: string;
	references: string[];
	text: string;
	hasHtml: boolean;
	remoteImages: boolean;
	attachments: Attachment[];
};
export type MessagePage = { messages: Summary[]; total: number; page: number; pageSize: number };
export type MsgRef = { folder: string; uid: number };
export type MailPrefs = { name: string; signature: string; remoteImages: boolean };
export type Contact = { id: number; name: string; email: string };

// What the compose form starts from.
export type Draft = {
	to: string;
	cc: string;
	bcc: string;
	subject: string;
	html: string;
	inReplyTo?: string;
	references?: string[];
	answered?: MsgRef;
	draft?: MsgRef;
	// sync: the files list is not read back from ref yet; read it before the next save.
	keep?: { ref: MsgRef; files: Attachment[]; sync?: boolean };
};

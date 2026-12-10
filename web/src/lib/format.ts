const num = (n: number, digits = 0) =>
	n.toLocaleString('en-US', { minimumFractionDigits: digits, maximumFractionDigits: digits });

// bytes writes a size the way the mail clients do: KB, MB, GB.
export function bytes(n: number | null): string {
	if (n === null) return 'Unavailable';
	if (n === 0) return 'Empty';
	const mb = n / (1 << 20);
	if (mb < 1) return `${num(Math.max(1, Math.round(n / 1024)))} KB`;
	if (mb < 1024) return `${num(Math.round(mb))} MB`;
	return `${num(mb / 1024, 1)} GB`;
}

const full = new Intl.DateTimeFormat('en-US', {
	day: 'numeric',
	month: 'short',
	year: 'numeric',
	hour: 'numeric',
	minute: '2-digit'
});
const day = new Intl.DateTimeFormat('en-US', { day: 'numeric', month: 'short', year: 'numeric' });

export const when = (iso: string) => full.format(new Date(iso));
export const onDay = (iso: string) => day.format(new Date(iso));

export const clock = new Intl.DateTimeFormat('en-US', { hour: 'numeric', minute: '2-digit' });
const short = new Intl.DateTimeFormat('en-US', { day: 'numeric', month: 'short' });

// mailDate is the date column of a message list: the time today, the day this year,
// the full date before that.
export function mailDate(iso: string): string {
	const d = new Date(iso);
	const now = new Date();
	if (isNaN(d.getTime()) || d.getFullYear() < 1980) return '';
	if (d.toDateString() === now.toDateString()) return clock.format(d);
	return d.getFullYear() === now.getFullYear() ? short.format(d) : day.format(d);
}

// fileSize is the size of an attachment.
export function fileSize(n: number): string {
	if (n < 1024) return `${n} B`;
	if (n < 1 << 20) return `${num(Math.round(n / 1024))} KB`;
	return `${num(n / (1 << 20), 1)} MB`;
}

// Older audit records retain the action IDs originally written by the server.
const legacyActions: Record<string, string> = {
	'login.gagal': 'login.failed',
	'admin.buat': 'admin.create',
	'admin.hapus': 'admin.delete',
	'domain.buat': 'domain.create',
	'domain.hapus': 'domain.delete',
	'mailbox.buat': 'mailbox.create',
	'mailbox.pemulihan': 'mailbox.recovery',
	'mailbox.aktif': 'mailbox.enable',
	'mailbox.nonaktif': 'mailbox.disable',
	'mailbox.hapus': 'mailbox.delete',
	'alias.buat': 'alias.create',
	'alias.hapus': 'alias.delete'
};

const actions: Record<string, string> = {
	login: 'Sign in',
	'login.failed': 'Sign-in failed',
	'admin.create': 'Admin created',
	'admin.password': 'Admin password changed',
	'admin.delete': 'Admin removed',
	'domain.create': 'Domain added',
	'domain.delete': 'Domain deleted',
	'mailbox.create': 'Mailbox created',
	'mailbox.recovery': 'Recovery request',
	'mailbox.password': 'Password changed',
	'mailbox.enable': 'Mailbox enabled',
	'mailbox.disable': 'Mailbox disabled',
	'mailbox.delete': 'Mailbox deleted',
	'alias.create': 'Alias added',
	'alias.delete': 'Alias deleted'
};

const canonicalAction = (action: string) => Object.hasOwn(legacyActions, action) ? legacyActions[action] : action;

export const actionText = (action: string) => {
	const key = canonicalAction(action);
	return Object.hasOwn(actions, key) ? actions[key] : action;
};

export const isFailedLogin = (action: string) => canonicalAction(action) === 'login.failed';

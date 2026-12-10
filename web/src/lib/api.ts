import { app, notify } from './session.svelte';

export class ApiError extends Error {
	constructor(
		public status: number,
		message: string
	) {
		super(message);
	}
}

// api calls the Avion JSON API. Writes carry X-Avion so the server can tell them
// from cross-site form posts.
export type ApiOptions = {
	// keepSession leaves the session alone on a 401, for callers that must save the
	// user's work (an unsent message) before the sign-in screen replaces the page.
	keepSession?: boolean;
};

// endSession drops the half of the session that a 401 on path belongs to: mail
// endpoints end the mailbox session, everything else ends the admin session.
export function endSession(path: string) {
	const s = app.session;
	if (!s) return;
	const mail = path === '/mail' || path.startsWith('/mail/');
	const had = mail ? !!s.mailbox : !!s.user;
	if (mail) s.mailbox = null;
	else s.user = null;
	if (had) notify('fail', 'Your session ended. Sign in again.');
}

export async function api<T>(method: string, path: string, body?: unknown, opts: ApiOptions = {}): Promise<T> {
	const headers: Record<string, string> = { 'X-Avion': '1' };
	// A form goes as it is (the browser writes its boundary); everything else is JSON.
	const form = body instanceof FormData;
	if (body !== undefined && !form) headers['Content-Type'] = 'application/json';
	let res: Response;
	try {
		res = await fetch('/api' + path, {
			method,
			headers,
			body: body === undefined ? undefined : form ? body : JSON.stringify(body),
			credentials: 'same-origin'
		});
	} catch {
		throw new ApiError(0, 'Could not connect to Avion. Check that the service is running.');
	}
	const data = res.headers.get('content-type')?.includes('json') ? await res.json() : null;
	if (!res.ok) {
		if (res.status === 401 && !opts.keepSession) endSession(path);
		throw new ApiError(res.status, data?.error ?? `Request failed (${res.status})`);
	}
	return data as T;
}

export const get = <T>(path: string) => api<T>('GET', path);
export const post = <T>(path: string, body?: unknown, opts?: ApiOptions) => api<T>('POST', path, body ?? {}, opts);
export const put = <T>(path: string, body: unknown) => api<T>('PUT', path, body);
export const del = <T>(path: string) => api<T>('DELETE', path);

export const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));

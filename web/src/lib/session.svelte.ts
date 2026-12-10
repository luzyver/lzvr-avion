import type { Session } from './types';

// Shared app state: the signed-in session and a short-lived notice.
export const app = $state<{ session: Session | null; notice: { kind: 'ok' | 'fail'; text: string } | null }>({
	session: null,
	notice: null
});

let timer: ReturnType<typeof setTimeout> | undefined;

export function notify(kind: 'ok' | 'fail', text: string) {
	app.notice = { kind, text };
	clearTimeout(timer);
	timer = setTimeout(() => (app.notice = null), kind === 'fail' ? 9000 : 4000);
}

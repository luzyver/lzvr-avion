// Shared between the webmail header (in the layout) and the mailbox page: whether the
// folder sidebar is folded to a rail on a wide screen, and whether the folder drawer is
// open on a narrow one.
const foldKey = 'avion.mail.folded';

function readFolded() {
	try {
		return localStorage.getItem(foldKey) === '1';
	} catch {
		return false;
	}
}

export const mailUI = $state({ folded: typeof localStorage === 'undefined' ? false : readFolded(), drawer: false });

export function setFolded(on: boolean) {
	mailUI.folded = on;
	try {
		localStorage.setItem(foldKey, on ? '1' : '0');
	} catch {
		// storage blocked: keep it for this visit
	}
}

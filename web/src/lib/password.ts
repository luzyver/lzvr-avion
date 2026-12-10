// No 0/O, 1/l/I: the password is often read out or retyped.
const alphabet = 'abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789';

// randomPassword makes a password in the browser; the server only ever sees it once,
// when it is saved.
export function randomPassword(length = 20): string {
	const limit = 256 - (256 % alphabet.length);
	let out = '';
	while (out.length < length) {
		for (const b of crypto.getRandomValues(new Uint8Array(length * 2))) {
			// Bytes past the last full multiple would favour the first letters.
			if (b < limit && out.length < length) out += alphabet[b % alphabet.length];
		}
	}
	return out;
}

// The server refuses longer passwords (auth.MaxPasswordLen); it counts characters, like maxlength.
export const MAX_PASSWORD = 256;

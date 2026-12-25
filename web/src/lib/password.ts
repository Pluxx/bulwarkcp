const CHARS = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_';

const random = () => [...crypto.getRandomValues(new Uint8Array(24))].map((byte) => CHARS[byte & 63]).join('');

/** Nearly 144 random bits. The 64 characters are equally likely, and none of them needs quoting anywhere. */
export function newPassword(): string {
  for (;;) {
    const password = random();
    if ([/[A-Z]/, /[a-z]/, /\d/, /[-_]/].every((kind) => kind.test(password))) return password; // TYPO3 wants one of each
  }
}

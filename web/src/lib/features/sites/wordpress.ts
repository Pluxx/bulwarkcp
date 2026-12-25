import type { Schemas } from '#lib/api/types.ts';
import { messages } from '#lib/i18n/index.ts';
import { newPassword } from '#lib/password.ts';

const t = messages('sites.wordpressCheck', {
  noTitle: 'Enter a title for the site.', badUser: 'Use letters, digits and . _ @ - without spaces.', badEmail: 'Enter an email address.', short: 'Use at least 12 characters.', spaces: 'The password cannot start or end with a space.',
});

export type WordPressSetup = Schemas['WordPressSetup'];

/** WordPress, TYPO3 and Drupal ask for the same things. */
export type AdminSetup = WordPressSetup;

let generated = '';
export const generatePassword = () => (generated = newPassword());
export const isGenerated = (password: string) => password !== '' && password === generated;

export const newSetup = (email = ''): WordPressSetup => ({ title: '', admin_user: '', admin_email: email, admin_password: generatePassword() });

/** What the server would refuse, by field. */
export const setupProblems = ({ title, admin_user: user, admin_email: email, admin_password: password }: WordPressSetup) => ({
  title: !title.trim() && t('noTitle'),
  admin_user: !/^[A-Za-z0-9._@-]{1,60}$/.test(user) && t('badUser'),
  admin_email: !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email.trim()) && t('badEmail'),
  admin_password: ([...password].length < 12 && t('short')) || (password.trim() !== password && t('spaces')),
});

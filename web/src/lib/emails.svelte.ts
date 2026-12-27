/** Whole email addresses, for as long as somebody wants to see them. Not stored: a page that loads starts with short ones. */
class Emails {
  shown = $state(false);
}
export const emails = new Emails();

/** Whole email addresses, until the time of the account is over. Not stored: a page that loads starts with short ones. */
class Emails {
  shown = $state(false);
  /** How long they stay, from the session. */
  minutes = 5;
}
export const emails = new Emails();

/** Also in time after the computer slept, when timers stand still. Returns how to call it off. */
export function hideLater(hide: () => void): () => void {
  const end = Date.now() + emails.minutes * 60_000;
  const stop = () => {
    clearTimeout(timer);
    document.removeEventListener('visibilitychange', check);
  };
  const check = () => {
    if (Date.now() < end) return;
    stop();
    hide();
  };
  const timer = setTimeout(check, end - Date.now() + 50);
  document.addEventListener('visibilitychange', check);
  return stop;
}

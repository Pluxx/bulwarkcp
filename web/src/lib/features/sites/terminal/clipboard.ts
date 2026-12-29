/** Text without control characters: pasted ones could end the paste early and run as if typed. */
export const harmless = (text: string): string => text.replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f-\u009f]/g, '');

const MAX_COPY = 1_400_000;

/** What a program asks to copy (OSC 52), or nothing. The clipboard itself is never told to a program. */
export function copiedBy(sequence: string): string {
  const encoded = sequence.slice(sequence.indexOf(';') + 1);
  if (encoded === '?' || encoded.length > MAX_COPY) return '';
  try {
    return harmless(new TextDecoder().decode(Uint8Array.from(atob(encoded), (char) => char.charCodeAt(0))));
  } catch {
    return '';
  }
}

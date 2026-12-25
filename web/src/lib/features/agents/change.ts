export type ChangeLine = { sign: '+' | '-' | ' '; text: string };

/** Lines of a proposal: "- name: value" before, "+ name: value" after. */
export const changeLines = (diff: string): ChangeLine[] =>
  diff.replace(/\n$/, '').split('\n').map((line) => {
    const sign = line[0] === '+' || line[0] === '-' ? line[0] : ' ';
    return { sign, text: sign === ' ' ? line : line.slice(1).replace(/^ /, '') };
  });

/** 125 becomes "2:05". */
export const countdown = (seconds: number) => `${Math.floor(Math.max(0, seconds) / 60)}:${String(Math.max(0, Math.floor(seconds)) % 60).padStart(2, '0')}`;

import { expect, it } from 'vitest';
import { folderOf, linesOf } from '#lib/features/coding/git.ts';

it('reads the lines of a diff', () => {
  expect(linesOf('diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1 @@\n same\n-old\n+new\n\\ No newline\n')).toEqual([
    { text: '@@ -1 +1 @@', sign: '@' }, { text: 'same', sign: ' ' }, { text: 'old', sign: '-' }, { text: 'new', sign: '+' }, { text: ' No newline', sign: ' ' },
  ]);
  expect(linesOf('')).toEqual([]);
  expect(linesOf('diff --git a/x b/x\nBinary files a/x and b/x differ\n')).toHaveLength(1);
});

it('names the folder like the repository', () => {
  expect(['git@github.com:me/shop.git', 'https://example.org/a/b.c/', ' git@host:x ', ''].map(folderOf)).toEqual(['shop', 'b.c', 'x', '']);
});

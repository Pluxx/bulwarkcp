/** Tells what somebody has typed, trimmed, once they pause for `wait` ms. */
export function afterTyping(input: () => string, tell: (text: string) => void, wait: number): void {
  $effect(() => {
    const text = input().trim();
    const timer = setTimeout(() => tell(text), wait);
    return () => clearTimeout(timer);
  });
}

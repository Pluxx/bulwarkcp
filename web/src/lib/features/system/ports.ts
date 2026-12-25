/** Who can reach a program that listens on this address, before the firewall. */
export function reachOf(address: string): 'local' | 'every' | 'one' {
  const plain = address.replace(/^\[|\]$/g, '').replace(/%.*$/, '');
  if (/^(::ffff:)?127\./.test(plain) || plain === '::1') return 'local';
  return ['0.0.0.0', '::', '*', ''].includes(plain) ? 'every' : 'one';
}

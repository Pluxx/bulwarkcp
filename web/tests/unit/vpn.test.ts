import { expect, test } from 'vitest';
import { staleKeys } from '#lib/events/invalidate.ts';
import { commandsFor, fileName, isConnected, isEndpoint, isPort, parseDns } from '#lib/features/vpn/vpn.ts';
import { keys } from '#lib/keys.ts';

test('a device is connected for three minutes after it was last heard', () => {
  expect([1000, 821, 820, 1005, 0].map((handshake_at) => isConnected({ handshake_at }, 1000))).toEqual([true, true, false, true, false]);
  expect(isConnected({ handshake_at: 0 }, 60)).toBe(false);
});

test('takes one or two name servers, however they are separated', () => {
  expect(['9.9.9.9', ' 9.9.9.9 ,149.112.112.112 ', '1.1.1.1 1.0.0.1'].map(parseDns)).toEqual(['9.9.9.9', '9.9.9.9, 149.112.112.112', '1.1.1.1, 1.0.0.1']);
  expect(['', ' , ', '9.9.9', '9.9.9.256', 'dns.quad9.net', '2620:fe::fe', '1.1.1.1,1.0.0.1,9.9.9.9'].map(parseDns)).toEqual(Array(7).fill(undefined));
});

test('takes a name or an address to connect to, without more around it', () => {
  expect(['vpn.example.com', 'example.xn--p1ai', '203.0.113.7', '2001:db8::7', '::1'].filter((text) => !isEndpoint(text))).toEqual([]);
  expect(['', 'localhost', 'https://vpn.example.com', 'vpn.example.com:51820', 'vpn.example.com/', '203.0.113.7:51820', '-a.example.com', 'a b.com', '203.0.113.300', `${'a.'.repeat(130)}com`].filter(isEndpoint)).toEqual([]);
  expect([1023, 1024, 65535, 65536, 1024.5, null].map(isPort)).toEqual([false, true, true, false, false, false]);
});

test('names the file so that every app of WireGuard takes it', () => {
  expect(['panel.example.com', '203.0.113.10', '2001:db8::7', 'a-very-long-server-name.example.com'].map(fileName)).toEqual(['vpn-panel.conf', 'vpn-203-0-113-1.conf', 'vpn-2001-db8-7.conf', 'vpn-a-very-long.conf']);
});

test('the command opens the port that is set, and jobs of the VPN refresh its page', () => {
  expect(commandsFor(51821).port).toBe('sudo ufw allow 51821/udp');
  expect(staleKeys({ type: 'job', data: { id: 1, kind: 'vpn.apply' } } as never)).toContainEqual(keys.vpn);
  expect(staleKeys({ type: 'job', data: { id: 1, kind: 'site.apply' } } as never)).not.toContainEqual(keys.vpn);
});

import type { components } from '../src/lib/api/schema.d.ts';
import { drop, find, MockError, qrSvg, startJob, type Handler } from './handlers.ts';
import { DAY, MIB, perWorld } from './shared.ts';
import type { World } from './world.ts';

type S = components['schemas'];

/**
 * World option `vpn`, several with commas: none (no device), full (50), here (the person came through the laptop), internet (off), closed (the panel has no address),
 * nameless (no address to connect to), mapped (a public address in front of the server), down, blocked and odd (two warnings each), connects (a new device connects after two seconds), fails (jobs fail).
 */
const is = (world: World, what: string) => world.vpn.split(',').includes(what);

const { get: stateOf } = perWorld((world) => {
  const now = world.now();
  const device = (id: number, name: string, more: Partial<S['VpnDevice']> = {}): S['VpnDevice'] => ({ id, name, address: `10.77.0.${id + 1}`, everything: false, created_at: now - 20 * DAY, handshake_at: 0, received: 0, sent: 0, ...more });
  const devices = [
    device(1, 'Laptop', { handshake_at: now - 40, received: 91 * MIB, sent: 1300 * MIB }),
    device(2, 'My phone', { everything: !is(world, 'internet'), handshake_at: now - 3 * DAY, received: 12 * MIB, sent: 230 * MIB }),
    device(3, 'Tablet in the living room with a rather long name', { created_at: now - 600 }),
  ];
  const vpn: S['Vpn'] = {
    network: '10.77.0.0/24', port: 51820, internet: !is(world, 'internet'), panel: !is(world, 'closed'), panel_possible: !is(world, 'closed'), dns: '9.9.9.9', endpoint: is(world, 'nameless') ? '' : 'panel.example.com', up: !is(world, 'down'), current: is(world, 'here') ? 1 : 0,
    mapped: is(world, 'mapped') ? ['9.9.9.10'] : [],
    warnings: [...(is(world, 'blocked') ? ['port_closed', 'forward_dropped'] as const : []), ...(is(world, 'odd') ? ['network_taken', 'other_route'] as const : [])],
    devices: is(world, 'none') ? [] : is(world, 'full') ? Array.from({ length: 50 }, (_, i) => device(i + 1, `Device ${i + 1}`, { handshake_at: now - DAY })) : devices,
  };
  return vpn;
});

const outcome = (world: World) => (is(world, 'fails') ? { fails: 'The network interface could not be changed.' } : {});

export const vpnHandlers = {
  getVpn: ({ world }) => stateOf(world),
  setVpn({ world, body }) {
    const vpn = stateOf(world);
    if (body.port === 25565) throw new MockError(422, 'invalid', 'Port 25565 is used already.', 'port');
    if (body.panel && !vpn.panel_possible) throw new MockError(409, 'conflict', 'The panel has no address yet.', 'panel');
    return startJob(world, 'vpn.apply', 'Change the VPN', { ...outcome(world), onDone: () => void Object.assign(vpn, body) });
  },
  addVpnDevice({ world, body }): S['VpnDeviceAdded'] {
    const vpn = stateOf(world);
    if (body.everything && !vpn.internet) throw new MockError(422, 'invalid', 'Switch on the internet through the server first.', 'everything');
    if (!vpn.endpoint) throw new MockError(409, 'no_endpoint', 'The panel doesn\'t know at which name or address devices find this server. Enter it in the settings of the VPN.');
    const id = world.id();
    const device: S['VpnDevice'] = { id, name: body.name, address: `10.77.0.${vpn.devices.length + 2}`, everything: body.everything, created_at: world.now(), handshake_at: 0, received: 0, sent: 0 };
    vpn.devices.push(device);
    const connect = () => setTimeout(() => Object.assign(device, { handshake_at: world.now(), received: MIB, sent: MIB }), 2000).unref();
    const { job_id } = startJob(world, 'vpn.apply', `Add ${body.name} to the VPN`, { ...outcome(world), onDone: () => void (is(world, 'connects') && connect()) });
    const config = `[Interface]\nPrivateKey = mockPrivateKeyOfTheDevice0000000000000000000=\nAddress = ${device.address}/32\n${body.everything ? `DNS = ${vpn.dns}\n` : ''}\n[Peer]\nPublicKey = mockPublicKeyOfTheServer00000000000000000000=\nAllowedIPs = ${body.everything ? '0.0.0.0/0, ::/0' : '10.77.0.1/32'}\nEndpoint = ${vpn.endpoint}:${vpn.port}\n`;
    return { job_id, id, config, qr_svg: qrSvg() };
  },
  deleteVpnDevice({ world, params }) {
    const vpn = stateOf(world);
    const { id, name } = find(vpn.devices, params.id);
    if (id === vpn.current) throw new MockError(409, 'conflict', 'You are connected through this device.');
    return startJob(world, 'vpn.apply', `Remove ${name} from the VPN`, { ...outcome(world), onDone: () => drop(vpn.devices, params.id) });
  },
} satisfies Record<string, Handler>;

import { api, ok } from '#lib/api/client.ts';
import { keys } from '#lib/keys.ts';

export const systemOptions = () => ({ queryKey: keys.system.info, queryFn: () => ok(api.GET('/system')) });
export const packagesOptions = () => ({ queryKey: keys.system.packages, queryFn: () => ok(api.GET('/system/packages')) });
/** Temperature and usage change, so it is read again every minute while the page is visible. */
export const hardwareOptions = () => ({ queryKey: keys.system.hardware, queryFn: () => ok(api.GET('/system/hardware')), refetchInterval: 60_000 });
export const packsOptions = () => ({ queryKey: keys.system.packs, queryFn: () => ok(api.GET('/packs')) });
export const softwareOptions = () => ({ queryKey: keys.system.software, queryFn: () => ok(api.GET('/system/software')) });

/** Through an SSH tunnel the panel stays reachable, whatever happens to nginx or the host name. */
export const viaTunnel = () => /^(localhost|127(\.\d+){3}|\[::1\])$/.test(location.hostname);
export const panelUpdateOptions = () => ({ queryKey: keys.system.panel, queryFn: () => ok(api.GET('/system/panel-update')) });

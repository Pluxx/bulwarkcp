import { messages } from '#lib/i18n/index.ts';

export const groupName = messages('monitoring.groups', {
  cpu: 'Processor', memory: 'Memory', disk: 'Disks', network: 'Network', temperature: 'Temperatures', power: 'Power and fans', system: 'System',
  services: 'Services', sites: 'Sites', stacks: 'Stacks',
});

export const unitName = messages('monitoring.units', {
  percent: 'percent', bytes: 'bytes', bytes_per_second: 'bytes per second', per_second: 'per second', count: 'number', celsius: 'degrees Celsius', rpm: 'turns per minute', watts: 'watts', volts: 'volts',
  megahertz: 'clock speed', seconds: 'time', milliseconds: 'milliseconds',
});

export const kindName = messages('channels.kinds', { email: 'Email', ntfy: 'ntfy', telegram: 'Telegram', slack: 'Slack', discord: 'Discord', webhook: 'Webhook' });
export const severityName = messages('channels.severity', { info: 'Everything', warning: 'Warnings and critical alerts', critical: 'Only critical alerts' });

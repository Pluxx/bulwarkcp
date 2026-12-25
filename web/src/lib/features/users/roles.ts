import type { Role } from '#lib/api/types.ts';
import { messages } from '#lib/i18n/index.ts';

export const ROLES: Role[] = ['viewer', 'developer', 'admin', 'owner', 'customer'];
export const roleName = messages('users.roles', { viewer: 'Viewer', developer: 'Developer', admin: 'Admin', owner: 'Owner', customer: 'Customer' });
export const roleHelp = messages('users.roles.help', {
  viewer: 'Looks at chosen sites: status, logs and metrics. Changes nothing.',
  developer: 'Works on chosen sites: files, deployments, databases, certificates and backups.',
  admin: 'Runs the whole server and all sites: creates and deletes sites, firewall, updates, Docker.',
  owner: 'Everything an admin does, and also users, settings, features and AI agents.',
  customer: 'Creates and manages only their own sites and databases, within the limits you set. Sees nothing of the server.',
});
/** See nothing without a site. */
export const needsSites = (role: Role) => role === 'viewer' || role === 'developer';
/** Admins and owners reach every site, so choosing some would mean nothing. A customer can also create their own. */
export const choosesSites = (role: Role) => needsSites(role) || role === 'customer';

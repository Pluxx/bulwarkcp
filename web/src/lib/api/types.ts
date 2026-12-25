import type { components, operations } from './schema.d.ts';

export type Schemas = components['schemas'];
export type OperationId = keyof operations;
export type Role = Schemas['User']['role'];
export type FeatureName = Schemas['FeatureName'];
export type SessionInfo = Schemas['SessionInfo'];
export type Job = Schemas['Job'];

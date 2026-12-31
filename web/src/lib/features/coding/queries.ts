import { queryOptions } from '@tanstack/svelte-query';
import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { keys } from '#lib/keys.ts';

export type Coding = Schemas['Coding'];
export type Tool = Schemas['CodingTool'];
export type Workspace = Schemas['CodingWorkspace'];
export type Console = Schemas['CodingConsole'];

export const codingOptions = () => queryOptions({ queryKey: keys.coding, queryFn: () => ok(api.GET('/coding')) });

export const studioOptions = () => queryOptions({ queryKey: keys.studio, queryFn: () => ok(api.GET('/coding/studio')) });

export const reviewerOptions = (id: number) => queryOptions({ queryKey: keys.workspaceReviewer(id), queryFn: () => ok(api.GET('/coding/workspaces/{id}/reviewer', { params: { path: { id } } })) });

export const helpersOptions = (id: number) => queryOptions({ queryKey: keys.workspaceHelpers(id), queryFn: () => ok(api.GET('/coding/workspaces/{id}/helpers', { params: { path: { id } } })) });

export const boardOptions = (workspace: number) => queryOptions({ queryKey: keys.boards.one(workspace), queryFn: () => ok(api.GET('/coding/workspaces/{id}/board', { params: { path: { id: workspace } } })) });

/** Read anew whenever somebody opens it, and not while they read. */
export const cardOptions = (id: number) => queryOptions({ queryKey: keys.card(id), queryFn: () => ok(api.GET('/coding/cards/{id}', { params: { path: { id } } })), staleTime: 0, gcTime: 0 });

export const repositoriesOptions = (workspace: number) => queryOptions({ queryKey: keys.workspaceGit(workspace, 'projects'), queryFn: () => ok(api.GET('/coding/workspaces/{id}/git', { params: { path: { id: workspace } } })) });

export const gitStatusOptions = (workspace: number, folder: string) =>
  queryOptions({ queryKey: keys.workspaceGit(workspace, 'status', folder), queryFn: () => ok(api.GET('/coding/workspaces/{id}/git/status', { params: { path: { id: workspace }, query: { folder } } })) });

export const isReady = ({ version, builtin }: Tool) => builtin || version !== '';
export const toolName = (tools: Tool[], id: string) => tools.find((tool) => tool.id === id)?.name ?? id;
export const awake = (workspaces: Workspace[]) => workspaces.flatMap(({ consoles }) => consoles).filter((console) => console.awake);
export const waiting = (workspaces: Workspace[]) => awake(workspaces).filter(({ state }) => state === 'waiting');
/** The chosen title, else program and folder; "." is the folder of all projects. */
export const consoleName = (tools: Tool[], { title, tool, folder }: Console) => title || (folder === '.' ? toolName(tools, tool) : `${toolName(tools, tool)} · ${folder}`);

/** The awake console before or after this one, round in a circle. Undefined if there is no other. */
export function nextAwake(consoles: Console[], current: number, step: 1 | -1): number | undefined {
  const at = consoles.findIndex(({ id }) => id === current);
  const others = [...consoles.slice(at + 1), ...consoles.slice(0, Math.max(at, 0))].filter((console) => console.awake);
  return others.at(step === 1 ? 0 : -1)?.id;
}

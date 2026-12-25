import { api, ApiError, CancelledError, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { SseParser } from '#lib/events/connection.ts';
import { messages } from '#lib/i18n/index.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';
import { refreshSession } from '#lib/session.svelte.ts';
import { errorText } from '#lib/toast.svelte.ts';

const t = messages('assistant.chat', { cut: 'The connection broke off before the answer was complete.' });
export type Message = { role: 'user' | 'assistant'; text: string; tools: string[]; changes: number[]; stopped?: boolean; /** What it is doing before it answers. */ note?: string };
/** `code` as in the API, also for errors in the middle of an answer. */
export type Failure = { code: string; message: string };

const fromServer = ({ role, text, tools, change_set_id, change_set_ids }: Schemas['AiMessage']): Message => ({ role, text, tools: tools ?? [], changes: [...new Set(change_set_ids ?? (change_set_id ? [change_set_id] : []))] });
const aborted = (error: unknown) => error instanceof DOMException && error.name === 'AbortError';

/** The open conversation. It lives outside the panel, so an answer goes on while the panel is closed. */
class Chat {
  messages = $state<Message[]>([]);
  id = $state<number>();
  busy = $state(false);
  /** Why the open conversation can only be read. */
  closed = $state<Schemas['AiConversation']['closed']>();
  error = $state.raw<Failure>();
  #abort: AbortController | undefined;

  /** Shows a stored conversation, or an empty one. */
  open(conversation?: Schemas['AiConversation']): void {
    this.stop();
    this.#abort = undefined;
    this.busy = false;
    this.id = conversation?.id;
    this.closed = conversation?.closed;
    this.messages = conversation?.messages?.map(fromServer) ?? [];
    this.error = undefined;
  }

  stop(): void {
    this.#abort?.abort();
  }

  /** Asks and reads the answer as it is written. False when nothing was answered, so the question can be sent again. */
  async ask(text: string, context: string): Promise<boolean> {
    if (this.busy) return false;
    const abort = (this.#abort = new AbortController());
    this.busy = true;
    this.error = undefined;
    this.messages.push({ role: 'user', text, tools: [], changes: [] }, { role: 'assistant', text: '', tools: [], changes: [] });
    const list = this.messages;
    const answer = list.at(-1)!;
    try {
      await this.#read(answer, { text, context, ...(this.id && { conversation_id: this.id }) }, abort.signal);
    } catch (error) {
      if (abort.signal.aborted || aborted(error)) answer.stopped = true;
      else if (!(error instanceof CancelledError) && this.messages === list) this.#fail(error instanceof ApiError ? error.code : '', errorText(error) ?? '');
    }
    if (this.#abort === abort) this.busy = false;
    void queryClient.invalidateQueries({ queryKey: keys.ai.conversations });
    if (answer.text || answer.tools.length || answer.changes.length || answer.stopped) return true;
    list.splice(-2);
    return false;
  }

  #fail(code: string, message: string): void {
    this.error = { code, message };
    // An owner did that meanwhile: the panel shows it as soon as the session and the settings are read again.
    if (code === 'switched_off') void Promise.all([refreshSession(), queryClient.invalidateQueries({ queryKey: keys.ai.settings })]);
  }

  async #read(answer: Message, body: Schemas['AiAsk'], signal: AbortSignal): Promise<void> {
    const stream = (await ok(api.POST('/ai/ask', { body, parseAs: 'stream', signal }))) as unknown as ReadableStream<Uint8Array<ArrayBuffer>>;
    let complete = false;
    const parser = new SseParser((json, event) => {
      if (signal.aborted) return;
      const data = JSON.parse(json) as { text?: string; name?: string; id?: number; code?: string; message?: string; conversation_id?: number };
      // Known from the start, so that the conversation goes on after "Stop".
      this.id = data.conversation_id || this.id;
      if (event === 'text') answer.text += data.text ?? '';
      else if (event === 'note') answer.note = data.text ?? '';
      else if (event === 'tool' && data.name) answer.tools.push(data.name);
      else if (event === 'change_set' && data.id && !answer.changes.includes(data.id)) answer.changes.push(data.id);
      else if (event === 'done' || event === 'error') {
        complete = true;
        if (event === 'error') this.#fail(data.code ?? '', data.message ?? t('cut'));
      }
    });
    const reader = stream.pipeThrough(new TextDecoderStream()).getReader();
    signal.addEventListener('abort', () => void reader.cancel().catch(() => {}), { once: true }); // in WebKit an open read goes on after the abort
    for (let part = await reader.read(); !part.done; part = await reader.read()) parser.push(part.value);
    if (complete) return;
    if (signal.aborted) answer.stopped = true;
    else this.#fail('', t('cut'));
  }
}
export const chat = new Chat();

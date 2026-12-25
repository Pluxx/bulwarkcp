/** The assistant's panel, so that a button anywhere can open it with a question. */
class AssistantPanel {
  open = $state(false);
  /** A question that waits for the panel, which may have to load or to ask for consent first. */
  question = $state.raw<string>();

  toggle(): void {
    this.open = !this.open;
  }
  close(): void {
    this.open = false;
    this.question = undefined;
  }
  ask(question: string): void {
    this.question = question;
    this.open = true;
  }
}
export const assistantPanel = new AssistantPanel();

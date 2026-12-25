# 1. A root agent with typed operations
The API never runs anything as root. It calls a separate agent over a Unix socket with operations defined in `spec/agent/ops.yaml`; the agent
validates again and renders configs itself. Alternatives: sudo rules (hard to audit, argument injection), API as root (one bug is full control).
Cost: every new privileged feature needs a spec entry and a renderer.

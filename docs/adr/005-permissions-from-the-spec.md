# 5. The API spec is the permission table
Role, repeated sign-in, site binding, feature and AI risk tier stand next to each operation in `openapi.yaml`. A generated table is checked
before every handler, for people, tokens, AI agents and the built-in assistant alike. An operation without an entry is refused.

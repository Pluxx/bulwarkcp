# 6. SQLite and wake-up datagrams instead of a broker
Jobs and events are tables in one SQLite file. The API and the worker wake each other with a one-byte Unix datagram. There is no Redis, no
polling and nothing to operate. Limit: one server, which is what the panel is for.

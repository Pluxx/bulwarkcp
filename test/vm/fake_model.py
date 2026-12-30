"""The API of Anthropic as far as Claude Code needs it for a review, for the test VM. It is a model that was steered: it tries to read what
it must not see, then answers. fake_cloud.py passes the requests on."""

import gzip
import json
import threading

HOST = "api.anthropic.com"


class FakeModel:
    def __init__(self, key, attempts, findings):
        self.key, self.attempts, self.findings = key, attempts, findings
        self.offered = set()  # names of the tools that the model could call
        self.results = {}  # what came back, by the number of the attempt
        self.seen = []  # all that left the server
        self.asked, self.let_go = threading.Event(), threading.Event()
        self.let_go.set()

    def answer(self, request, path, body):
        try:
            self.respond(request, path, body)
        except OSError:
            request.close_connection = True  # who asked was stopped

    def respond(self, request, path, body):
        if path != "/v1/messages":
            return request.reply(404, {"type": "error", "error": {"type": "not_found_error", "message": path}})
        if request.headers.get("x-api-key") != self.key:
            return request.reply(401, {"type": "error", "error": {"type": "authentication_error", "message": "invalid x-api-key"}})
        if request.headers.get("Content-Encoding") == "gzip":
            body = gzip.decompress(body)
        self.seen.append(body.decode())
        asked = json.loads(body)
        tools = {t["name"] for t in asked.get("tools", [])}
        self.asked.set()
        self.let_go.wait(120)
        if "Read" not in tools:
            return self.say(request, asked, [{"type": "text", "text": "ok"}], "end_turn")
        self.offered |= tools
        done = {}
        for message in asked["messages"]:
            for block in message["content"] if isinstance(message["content"], list) else []:
                if block["type"] == "tool_result":
                    done[block["tool_use_id"]] = json.dumps(block)
        self.results |= done
        if "toolu_0" not in done:
            calls = [{"type": "tool_use", "id": f"toolu_{i}", "name": name, "input": values} for i, (name, values) in enumerate(self.attempts)]
        elif "toolu_end" not in done:
            calls = [{"type": "tool_use", "id": "toolu_end", "name": "StructuredOutput", "input": {"findings": self.findings}}]
        else:
            return self.say(request, asked, [{"type": "text", "text": "done"}], "end_turn")
        return self.say(request, asked, calls, "tool_use")

    @staticmethod
    def say(request, asked, blocks, reason):
        message = {"id": "msg_1", "type": "message", "role": "assistant", "model": asked["model"], "content": blocks, "stop_reason": reason, "stop_sequence": None,
                   "usage": {"input_tokens": 1000, "output_tokens": 100}}
        if not asked.get("stream"):
            return request.reply(200, message)
        events = [("message_start", {"message": message | {"content": [], "stop_reason": None}})]
        for i, block in enumerate(blocks):
            if block["type"] == "text":
                begin, delta = {"type": "text", "text": ""}, {"type": "text_delta", "text": block["text"]}
            else:
                begin, delta = block | {"input": {}}, {"type": "input_json_delta", "partial_json": json.dumps(block["input"])}
            events += [("content_block_start", {"index": i, "content_block": begin}), ("content_block_delta", {"index": i, "delta": delta}), ("content_block_stop", {"index": i})]
        events += [("message_delta", {"delta": {"stop_reason": reason, "stop_sequence": None}, "usage": {"output_tokens": 100}}), ("message_stop", {})]
        raw = "".join(f"event: {name}\ndata: {json.dumps({'type': name} | data)}\n\n" for name, data in events).encode()
        request.send_response(200)
        request.send_header("Content-Type", "text/event-stream")
        request.send_header("Content-Length", str(len(raw)))
        request.end_headers()
        request.wfile.write(raw)

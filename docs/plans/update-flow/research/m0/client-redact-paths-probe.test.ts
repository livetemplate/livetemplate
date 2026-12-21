import { LiveTemplateClient } from "../livetemplate-client";
import { installFetchStub, installMockWebSocket, mockSockets } from "./helpers/mock-connect";

const SECRET = "SECRET-111";

function wire(html: string): HTMLDivElement {
  const w = document.createElement("div");
  w.setAttribute("data-lvt-id", "probe");
  w.innerHTML = html;
  document.body.appendChild(w);
  return w;
}

function allOutgoing(): string[] {
  const out: string[] = [];
  for (const s of mockSockets) out.push(...s.sent);
  const f = (globalThis as any).fetch as jest.Mock;
  for (const call of f.mock.calls) {
    const body = call[1]?.body;
    if (body == null) continue;
    if (body instanceof FormData) {
      for (const [k, v] of body.entries()) out.push(`${k}=${String(v)}`);
    } else out.push(String(body));
  }
  return out;
}

describe("redact probe: every outgoing message", () => {
  let client: LiveTemplateClient;
  beforeEach(() => {
    jest.useFakeTimers();
    document.body.replaceChildren();
    localStorage.clear();
    installMockWebSocket();
    installFetchStub();
    history.replaceState(null, "", "/test");
  });
  afterEach(() => {
    client?.disconnect();
    jest.useRealTimers();
    jest.restoreAllMocks();
  });
  async function connect() {
    client = new LiveTemplateClient({ logLevel: "error" });
    const p = client.connect();
    await jest.advanceTimersByTimeAsync(0);
    mockSockets[0]?.simulateOpen();
    await p;
  }

  it("A: lvt-on:input on a nameless redacted input", async () => {
    const w = wire(`<input id="i" data-lvt-redact="ssn" lvt-on:input="Typed">`);
    await connect();
    const i = w.querySelector("input")!;
    i.value = SECRET;
    i.dispatchEvent(new Event("input", { bubbles: true }));
    await jest.advanceTimersByTimeAsync(10);
    console.log("A", JSON.stringify(allOutgoing().filter((m) => m.includes("Typed"))));
  });

  it("B: form submit with a redacted control outside the form (form= attr)", async () => {
    const w = wire(`<form id="f" name="save"><button>go</button></form><input form="f" name="ssn" data-lvt-redact="ssn">`);
    await connect();
    (w.querySelector("input") as HTMLInputElement).value = SECRET;
    const form = w.querySelector("form")!;
    form.dispatchEvent(new SubmitEvent("submit", { bubbles: true, cancelable: true }));
    await jest.advanceTimersByTimeAsync(10);
    console.log("B", JSON.stringify(allOutgoing().filter((m) => m.includes("save"))));
  });

  it("C: lvt:pending detail on a redacted form", async () => {
    const w = wire(`<form name="save"><input name="ssn" data-lvt-redact="ssn"><button>go</button></form>`);
    await connect();
    (w.querySelector("input") as HTMLInputElement).value = SECRET;
    let seen = "";
    w.querySelector("form")!.addEventListener("lvt:pending", (e: any) => { seen = JSON.stringify(e.detail); });
    w.querySelector("form")!.dispatchEvent(new SubmitEvent("submit", { bubbles: true, cancelable: true }));
    await jest.advanceTimersByTimeAsync(10);
    console.log("C pending=", seen, "sent=", JSON.stringify(allOutgoing().filter((m) => m.includes("save"))));
  });

  it("D: lvt-on:change on a form (not submit), HTTP fallback", async () => {
    const w = wire(`<form lvt-on:change="Edit"><input name="ssn" data-lvt-redact="ssn"></form>`);
    await connect();
    (client as any).useHTTP = true;
    const i = w.querySelector("input") as HTMLInputElement;
    i.value = SECRET;
    i.dispatchEvent(new Event("change", { bubbles: true }));
    await jest.advanceTimersByTimeAsync(10);
    console.log("D", JSON.stringify(allOutgoing().filter((m) => m.includes("Edit"))));
  });

  it("E: auto-wirer through the client send, queued before connect", async () => {
    const w = wire(`<input name="ssn" data-lvt-redact="ssn" value="">`);
    await connect();
    const aw = (client as any).changeAutoWirer;
    aw.setCapabilities(["change"]);
    aw.analyzeStatics({ s: ['<input name="ssn" data-lvt-redact="ssn" value="', '">'], "0": "" });
    aw.wireElements();
    const i = w.querySelector("input") as HTMLInputElement;
    i.value = SECRET;
    i.dispatchEvent(new Event("input", { bubbles: true }));
    await jest.advanceTimersByTimeAsync(2000);
    console.log("E", JSON.stringify(allOutgoing().filter((m) => m.includes("change"))));
  });
});

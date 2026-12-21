import { ChangeAutoWirer } from "../state/change-auto-wirer";
import { createLogger } from "../utils/logger";
import { EventDelegator } from "../dom/event-delegation";
it("auto-wirer sends the raw value of a redacted field", () => {
  jest.useFakeTimers();
  const w = document.createElement("div"); document.body.appendChild(w);
  w.innerHTML = '<input name="ssn" data-lvt-redact="ssn" value="">';
  const sent: any[] = [];
  const a = new ChangeAutoWirer({ getWrapperElement: () => w, send: (m: any) => sent.push(m) }, createLogger({ scope: "x", level: "silent" }));
  a.setCapabilities(["change"]);
  a.analyzeStatics({ s: ['<input name="ssn" data-lvt-redact="ssn" value="', '">'], "0": "" } as any);
  a.wireElements();
  const i = w.querySelector("input")!; i.value = "111-22"; i.dispatchEvent(new Event("input", { bubbles: true }));
  jest.advanceTimersByTime(2000);
  console.log("SENT " + JSON.stringify(sent));
});

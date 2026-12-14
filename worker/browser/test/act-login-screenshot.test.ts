import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { REDACTED } from "../src/redact.js";
import { startTestWorker, type TestWorker } from "./harness.js";
import { startFixtureServer, type FixtureServer } from "./server.js";
import type { Diff, ScreenshotMark, SnapshotElement } from "../src/types.js";

function refFor(snapshot: Record<string, unknown>, name: string): string {
  const found = (snapshot["elements"] as SnapshotElement[]).find(
    (element) => element.name === name,
  );
  if (found === undefined) {
    throw new Error(`no element named ${name} in ${JSON.stringify(snapshot["elements"])}`);
  }
  return found.ref;
}

describe("running a short batch of steps", () => {
  let worker: TestWorker;
  let site: FixtureServer;

  beforeAll(async () => {
    site = await startFixtureServer();
    worker = await startTestWorker();
  });

  afterAll(async () => {
    await worker.stop();
    await site.stop();
  });

  it("returns one diff per step that ran", async () => {
    const page = await worker.result("open", { url: site.page("type-echo.html") });
    const box = refFor(page, "Post text");
    const result = await worker.result("act", {
      steps: [
        { method: "type", ref: box, text: "Nine years", expectation: "a heading saying Nine" },
        { method: "type", ref: box, text: " of DigiByte", expectation: "a heading saying DigiByte" },
      ],
    });
    const diffs = result["diffs"] as Diff[];
    expect(diffs).toHaveLength(2);
    for (const diff of diffs) {
      expect(diff.expectationMet).toBe(true);
      expect(diff.snapshot.url).toBe(site.page("type-echo.html"));
    }
  });

  it("stops as soon as one expectation fails", async () => {
    const page = await worker.result("open", { url: site.page("no-change-on-click.html") });
    const result = await worker.result("act", {
      steps: [
        { method: "click", ref: refFor(page, "Do nothing"), expectation: "something happens" },
        { method: "press", key: "Tab", expectation: "never reached" },
      ],
    });
    const diffs = result["diffs"] as Diff[];
    expect(diffs).toHaveLength(1);
    expect(diffs[0]?.expectationMet).toBe(false);
  });

  it("stops when the page moves out from under the batch", async () => {
    const page = await worker.result("open", { url: site.page("changes-on-click.html") });
    const result = await worker.result("act", {
      steps: [
        {
          method: "click",
          ref: refFor(page, "Compose"),
          expectation: "a Post button appears",
        },
        { method: "click", ref: refFor(page, "Done for now"), expectation: "the welcome screen" },
        { method: "press", key: "Tab", expectation: "never reached" },
      ],
    });
    const diffs = result["diffs"] as Diff[];
    expect(diffs).toHaveLength(2);
    expect(diffs[0]?.expectationMet).toBe(true);
    expect(diffs[1]?.urlChanged).toBe(true);
  });

  it("carries a scroll step, so a scroll rides in the batch beside the other actions", async () => {
    await worker.result("open", { url: site.page("more-on-scroll.html") });
    const result = await worker.result("act", {
      steps: [
        { method: "scroll", direction: "down", amount: 6, expectation: "another post" },
        { method: "scroll", direction: "down", amount: 6, expectation: "another post" },
      ],
    });
    const diffs = result["diffs"] as Diff[];
    expect(diffs).toHaveLength(2);
    for (const diff of diffs) {
      expect(diff.expectationMet).toBe(true);
      // The feed puts more posts up as it is scrolled, so a step that really
      // scrolled is a step that brought new articles with it.
      expect(diff.newElements.length).toBeGreaterThan(0);
      expect(diff.newElements.every((element) => element.role === "article")).toBe(true);
    }
  });

  it("refuses a scroll step whose direction is neither up nor down, and says which step", async () => {
    const refused = await worker.fails("act", {
      steps: [{ method: "scroll", direction: "sideways", expectation: "anything at all" }],
    });

    expect(refused.code).toBe(-32602);
    expect(refused.message).toContain("Step 1");
    expect(refused.message).toContain("sideways");
  });

  it("holds a key down for durationMs, releases it, and lets wait steps keep a batch moving", async () => {
    await worker.result("open", { url: site.page("no-change-on-click.html") });
    await worker.result("read", {
      ask: "(() => { window.__holdLog = []; window.addEventListener('keydown', e => { if (!e.repeat) window.__holdLog.push(['down', e.key, performance.now()]); }); window.addEventListener('keyup', e => window.__holdLog.push(['up', e.key, performance.now()])); return 'ok'; })()",
    });

    const startedAt = Date.now();
    const result = await worker.result("act", {
      steps: [
        { method: "hold", key: "w", durationMs: 200 },
        { method: "wait", durationMs: 120 },
      ],
    });
    const elapsedMs = Date.now() - startedAt;
    const diffs = result["diffs"] as Diff[];
    expect(diffs).toHaveLength(2);
    expect(diffs[0]?.expectationMet).toBe(true);
    expect(diffs[0]?.settled).toBe(true);
    expect(diffs[1]?.expectationMet).toBe(true);
    expect(diffs[1]?.settled).toBe(true);
    expect(elapsedMs).toBeLessThan(2000);

    const read = await worker.result("read", { ask: "window.__holdLog" });
    const log = JSON.parse(String(read["answer"])) as Array<[string, string, number]>;
    expect(log).toHaveLength(2);
    expect(log[0]?.[0]).toBe("down");
    expect(log[0]?.[1]).toBe("w");
    expect(log[1]?.[0]).toBe("up");
    expect(log[1]?.[1]).toBe("w");
    expect((log[1]?.[2] ?? 0) - (log[0]?.[2] ?? 0)).toBeGreaterThanOrEqual(150);
  });

  it("holds a chorded combo like Shift+KeyW cleanly and turns unknown keys into -32602 without killing Chrome", async () => {
    await worker.result("open", { url: site.page("no-change-on-click.html") });
    await worker.result("read", {
      ask: "(() => { window.__chordLog = []; window.addEventListener('keydown', e => { if (!e.repeat) window.__chordLog.push(['down', e.code, e.shiftKey]); }); window.addEventListener('keyup', e => window.__chordLog.push(['up', e.code])); return 'ok'; })()",
    });

    const result = await worker.result("act", {
      steps: [{ method: "hold", key: "Shift+KeyW", durationMs: 120 }],
    });
    const diffs = result["diffs"] as Diff[];
    expect(diffs).toHaveLength(1);
    expect(diffs[0]?.expectationMet).toBe(true);

    const read = await worker.result("read", { ask: "window.__chordLog" });
    const log = JSON.parse(String(read["answer"])) as Array<[string, string, boolean?]>;
    expect(log).toEqual([
      ["down", "ShiftLeft", true],
      ["down", "KeyW", true],
      ["up", "KeyW"],
      ["up", "ShiftLeft"],
    ]);

    const bad = await worker.fails("act", {
      steps: [{ method: "hold", key: "NotARealKey999", durationMs: 100 }],
    });
    expect(bad.code).toBe(-32602);
    // Chrome stays alive after the parameter error
    const stillAlive = await worker.result("read", { ask: "1 + 1" });
    expect(stillAlive["answer"]).toBe("2");
  });

  it("supports human hover, select, drag, and wheel steps inside act batches", async () => {
    await worker.result("open", { url: site.page("no-change-on-click.html") });
    await worker.result("read", {
      ask: `(() => {
        window.__human = { hovered: false, dragged: [], wheeled: 0, chosen: '' };
        const sel = document.createElement('select');
        sel.setAttribute('aria-label', 'Color');
        sel.innerHTML = '<option value="red">Red</option><option value="blue">Blue</option>';
        sel.addEventListener('change', () => { window.__human.chosen = sel.value; });
        document.body.appendChild(sel);
        const box = document.createElement('div');
        box.style.cssText = 'position:fixed;left:40px;top:40px;width:240px;height:240px;background:#ccc;';
        box.addEventListener('mouseenter', () => { window.__human.hovered = true; });
        box.addEventListener('mousedown', (e) => { window.__human.dragged.push(['down', Math.round(e.clientX), Math.round(e.clientY)]); });
        box.addEventListener('mouseup', (e) => { window.__human.dragged.push(['up', Math.round(e.clientX), Math.round(e.clientY)]); });
        box.addEventListener('wheel', (e) => { window.__human.wheeled += e.deltaY; });
        document.body.appendChild(box);
        return 'ready';
      })()`,
    });
    const fresh = await worker.result("read", {});
    const selectRef = refFor(fresh, "Color");

    const result = await worker.result("act", {
      steps: [
        { method: "hover", x: 100, y: 100 },
        { method: "select", ref: selectRef, text: "blue" },
        { method: "drag", x: 80, y: 80, toX: 200, toY: 160 },
        { method: "wheel", x: 150, y: 150, deltaY: -120 },
      ],
    });
    const diffs = result["diffs"] as Diff[];
    expect(diffs).toHaveLength(4);
    for (const diff of diffs) {
      expect(diff.expectationMet).toBe(true);
    }

    const after = await worker.result("read", { ask: "window.__human" });
    const state = JSON.parse(String(after["answer"])) as {
      hovered: boolean;
      chosen: string;
      dragged: Array<[string, number, number]>;
      wheeled: number;
    };
    expect(state.hovered).toBe(true);
    expect(state.chosen).toBe("blue");
    expect(state.dragged).toHaveLength(2);
    expect(state.dragged[0]?.[0]).toBe("down");
    expect(state.dragged[1]?.[0]).toBe("up");
    expect(state.dragged[1]?.[1]).toBeGreaterThan(150);
    expect(state.wheeled).toBe(-120);
  });

  it("normalizes common lowercase key aliases like ctrl+k, shift+w, esc, and space in press and hold", async () => {
    await worker.result("open", { url: site.page("simple.html") });
    await worker.result("read", {
      ask: `(() => {
        window.__keys = [];
        window.addEventListener("keydown", (e) => {
          window.__keys.push((e.ctrlKey ? "Ctrl+" : "") + (e.shiftKey ? "Shift+" : "") + e.key);
        });
        return "ready";
      })()`,
    });
    const result = await worker.result("act", {
      steps: [
        { method: "press", key: "ctrl+k" },
        { method: "press", key: "esc" },
        { method: "press", key: "space" },
        { method: "hold", key: "shift+w", durationMs: 80 },
      ],
    });
    const diffs = result["diffs"] as Diff[];
    expect(diffs).toHaveLength(4);
    const after = await worker.result("read", { ask: "window.__keys" });
    const keys = JSON.parse(String(after["answer"])) as string[];
    expect(keys.some((k) => k === "Ctrl+k" || k === "Ctrl+K")).toBe(true);
    expect(keys).toContain("Escape");
    expect(keys).toContain(" ");
    expect(keys.some((k) => k === "Shift+w" || k === "Shift+W")).toBe(true);
  });
});

describe("filling in a login from the vault", () => {
  let worker: TestWorker;
  let site: FixtureServer;
  const username = "nerdgenie-operator";
  const password = "hunter2-and-then-some";

  beforeAll(async () => {
    site = await startFixtureServer();
    worker = await startTestWorker();
  });

  afterAll(async () => {
    await worker.stop();
    await site.stop();
  });

  it("types the values, submits, and never hands any of them back", async () => {
    const page = await worker.result("open", { url: site.page("login.html") });
    const response = await worker.send("loginFill", {
      usernameRef: refFor(page, "Username"),
      passwordRef: refFor(page, "Password"),
      username,
      password,
    });
    const whole = JSON.stringify(response);
    expect(whole).not.toContain(username);
    expect(whole).not.toContain(password);
    expect(whole).toContain(REDACTED);
    expect("result" in response).toBe(true);
  });

  it("really did type them, because the form went through to the next page", async () => {
    const now = await worker.result("read");
    expect(now["url"]).toContain("signed-in.html");
    expect(now["title"]).toBe("Welcome back");
  });

  it("types a second-factor code into the field it was told to", async () => {
    const page = await worker.result("open", { url: site.page("two-factor.html") });
    const response = await worker.send("loginFill", {
      codeRef: refFor(page, "Code"),
      code: "314159",
    });
    expect(JSON.stringify(response)).not.toContain("314159");
  });
});

describe("taking a picture with the clickable elements numbered", () => {
  let worker: TestWorker;
  let site: FixtureServer;

  beforeAll(async () => {
    site = await startFixtureServer();
    worker = await startTestWorker();
  });

  afterAll(async () => {
    await worker.stop();
    await site.stop();
  });

  it("answers with a real picture and a list of the marks drawn on it", async () => {
    await worker.result("open", { url: site.page("links-and-form.html") });
    const result = await worker.result("screenshot");
    const picture = Buffer.from(String(result["pngBase64"]), "base64");
    expect([...picture.subarray(0, 4)]).toEqual([0x89, 0x50, 0x4e, 0x47]);
    const marks = result["marks"] as ScreenshotMark[];
    expect(marks.length).toBeGreaterThan(0);
    expect(marks.map((mark) => mark.number)).toEqual(marks.map((_, at) => at + 1));
    for (const mark of marks) {
      expect(mark.ref).toMatch(/^e\d+$/);
      expect(typeof mark.name).toBe("string");
    }
    expect(marks.some((mark) => mark.name === "Post" && mark.role === "button")).toBe(true);
  });

  it("does not number a heading or an article, which nobody clicks", async () => {
    await worker.result("open", { url: site.page("links-and-form.html") });
    const marks = (await worker.result("screenshot"))["marks"] as ScreenshotMark[];
    expect(marks.some((mark) => mark.role === "heading")).toBe(false);
    expect(marks.some((mark) => mark.role === "article")).toBe(false);
  });

  it("leaves no marks behind on the page it photographed", async () => {
    await worker.result("open", { url: site.page("links-and-form.html") });
    await worker.result("screenshot");
    const after = await worker.result("read");
    const names = (after["elements"] as SnapshotElement[]).map((element) => element.name);
    expect(names.some((name) => /^\d+$/.test(name))).toBe(false);
  });
});

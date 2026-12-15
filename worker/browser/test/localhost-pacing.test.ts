import { describe, expect, it } from "vitest";
import { dragPath, pacingForUrl } from "../src/pacing.js";

describe("localhost auto-fast pacing", () => {
  it("uses fast pacing on localhost, 127.0.0.1, and file URLs even when configured human", () => {
    expect(pacingForUrl("human", "http://127.0.0.1:8092/")).toBe("fast");
    expect(pacingForUrl("human", "http://localhost:3000/index.html")).toBe("fast");
    expect(pacingForUrl("human", "file:///tmp/test.html")).toBe("fast");
    expect(pacingForUrl("human", "https://example.com/")).toBe("human");
    expect(pacingForUrl("fast", "https://example.com/")).toBe("fast");
  });

  it("keeps intermediate drag steps on fast mode for canvas OrbitControls", () => {
    const pts = dragPath({ x: 100, y: 100 }, { x: 200, y: 200 }, "fast", () => 0.5);
    expect(pts.length).toBe(6);
    expect(pts[0]).toEqual({ x: 100, y: 100 });
    expect(pts[pts.length - 1]).toEqual({ x: 200, y: 200 });
  });
});

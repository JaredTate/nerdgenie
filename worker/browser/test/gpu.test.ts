import { describe, expect, it } from "vitest";
import { chooseLinuxGpuFlags, type DrmCard } from "../src/gpu.js";

const DUAL_7900_AND_IGPU: DrmCard[] = [
  { name: "card1", bootVga: false, vramTotalMiB: 24560, vramUsedMiB: 25, renderNode: "/dev/dri/renderD128" },
  { name: "card2", bootVga: false, vramTotalMiB: 24560, vramUsedMiB: 23768, renderNode: "/dev/dri/renderD129" },
  { name: "card3", bootVga: true, vramTotalMiB: 4096, vramUsedMiB: 300, renderNode: "/dev/dri/renderD130" },
];

describe("choosing safe Chrome GPU flags on multi-GPU Linux", () => {
  it("offloads Chrome to the idle discrete GPU and skips both the desktop iGPU and a busy LLM GPU", () => {
    expect(chooseLinuxGpuFlags(DUAL_7900_AND_IGPU)).toEqual([
      "--render-node-override=/dev/dri/renderD128",
      "--use-gl=angle",
      "--use-angle=gl",
    ]);
  });

  it("falls back to SwiftShader when all discrete GPUs are full so the desktop iGPU is never hit", () => {
    const bothFull: DrmCard[] = [
      { name: "card1", bootVga: false, vramTotalMiB: 24560, vramUsedMiB: 22500, renderNode: "/dev/dri/renderD128" },
      { name: "card2", bootVga: false, vramTotalMiB: 24560, vramUsedMiB: 23000, renderNode: "/dev/dri/renderD129" },
      { name: "card3", bootVga: true, vramTotalMiB: 4096, vramUsedMiB: 300, renderNode: "/dev/dri/renderD130" },
    ];
    expect(chooseLinuxGpuFlags(bothFull)).toEqual([
      "--use-gl=angle",
      "--use-angle=swiftshader",
      "--enable-unsafe-swiftshader",
    ]);
  });

  it("returns no extra flags when the boot GPU is already discrete or there are no discrete GPUs", () => {
    const singleDiscrete: DrmCard[] = [
      { name: "card1", bootVga: true, vramTotalMiB: 24560, vramUsedMiB: 500, renderNode: "/dev/dri/renderD128" },
    ];
    const igpuOnly: DrmCard[] = [
      { name: "card1", bootVga: true, vramTotalMiB: 4096, vramUsedMiB: 300, renderNode: "/dev/dri/renderD128" },
    ];
    expect(chooseLinuxGpuFlags(singleDiscrete)).toEqual([]);
    expect(chooseLinuxGpuFlags(igpuOnly)).toEqual([]);
  });

  it("honors explicit NERDGENIE_CHROME_GPU overrides", () => {
    expect(chooseLinuxGpuFlags(DUAL_7900_AND_IGPU, "default")).toEqual([]);
    expect(chooseLinuxGpuFlags(DUAL_7900_AND_IGPU, "swiftshader")).toEqual([
      "--use-gl=angle",
      "--use-angle=swiftshader",
      "--enable-unsafe-swiftshader",
    ]);
    expect(chooseLinuxGpuFlags(DUAL_7900_AND_IGPU, "/dev/dri/renderD129")).toEqual([
      "--render-node-override=/dev/dri/renderD129",
      "--use-gl=angle",
      "--use-angle=gl",
    ]);
  });
});

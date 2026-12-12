/**
 * Choosing a safe GPU render node for visible Chrome on multi-GPU Linux boxes.
 *
 * When a Linux workstation runs its desktop compositor (GNOME/Wayland) on a
 * small integrated GPU (<= 4 GiB VRAM) alongside one or more discrete GPUs
 * (>= 8 GiB VRAM), heavy WebGL pages inside Chrome can trigger an amdgpu page
 * fault on the iGPU and reset the desktop session. Routing Chrome to an idle
 * discrete render node (via --render-node-override) keeps WebGL fast and
 * leaves the desktop iGPU untouched; if every discrete card is full (for
 * example, loaded with a local LLM), falling back to SwiftShader avoids
 * touching the desktop iGPU too.
 */
import { readdir, readFile } from "node:fs/promises";
import { join } from "node:path";
import type { Logger } from "./log.js";

/** One DRM graphics device discovered under /sys/class/drm. */
export interface DrmCard {
  name: string;
  bootVga: boolean;
  vramTotalMiB: number;
  vramUsedMiB: number;
  renderNode: string;
}

const IGPU_MAX_VRAM_MIB = 4096;
const DISCRETE_MIN_VRAM_MIB = 8192;
const DISCRETE_MIN_FREE_MIB = 4096;

const SWIFTSHADER_FLAGS = [
  "--use-gl=angle",
  "--use-angle=swiftshader",
  "--enable-unsafe-swiftshader",
] as const;

function renderNodeFlags(node: string): string[] {
  return [`--render-node-override=${node}`, "--use-gl=angle", "--use-angle=gl"];
}

/**
 * Decide which Chrome GPU flags to pass on Linux from the cards present and
 * an optional NERDGENIE_CHROME_GPU override ("default", "swiftshader", or
 * "/dev/dri/renderD...").
 */
export function chooseLinuxGpuFlags(cards: readonly DrmCard[], override?: string): string[] {
  const chosen = override?.trim() ?? "";
  if (chosen === "default") {
    return [];
  }
  if (chosen === "swiftshader") {
    return [...SWIFTSHADER_FLAGS];
  }
  if (chosen.startsWith("/dev/dri/renderD")) {
    return renderNodeFlags(chosen);
  }
  const boot = cards.find((card) => card.bootVga);
  if (boot === undefined || boot.vramTotalMiB > IGPU_MAX_VRAM_MIB) {
    return [];
  }
  const discrete = cards.filter(
    (card) => !card.bootVga && card.vramTotalMiB >= DISCRETE_MIN_VRAM_MIB && card.renderNode !== "",
  );
  if (discrete.length === 0) {
    return [];
  }
  const ready = discrete
    .map((card) => ({ card, freeMiB: card.vramTotalMiB - card.vramUsedMiB }))
    .filter((entry) => entry.freeMiB >= DISCRETE_MIN_FREE_MIB)
    .sort((left, right) => right.freeMiB - left.freeMiB);
  if (ready.length > 0) {
    return renderNodeFlags(ready[0]!.card.renderNode);
  }
  return [...SWIFTSHADER_FLAGS];
}

async function readNumber(path: string): Promise<number> {
  try {
    const raw = (await readFile(path, "utf8")).trim();
    const parsed = Number.parseInt(raw, 10);
    return Number.isFinite(parsed) ? parsed : 0;
  } catch {
    return 0;
  }
}

async function readRenderNode(deviceDir: string): Promise<string> {
  try {
    const entries = await readdir(join(deviceDir, "drm"));
    const node = entries.find((entry) => /^renderD\d+$/.test(entry));
    return node === undefined ? "" : `/dev/dri/${node}`;
  } catch {
    return "";
  }
}

/** Read the DRM cards from Linux sysfs; returns [] on any other OS or error. */
export async function readLinuxDrmCards(sysfsRoot = "/sys/class/drm"): Promise<DrmCard[]> {
  if (process.platform !== "linux") {
    return [];
  }
  let entries: string[];
  try {
    entries = await readdir(sysfsRoot);
  } catch {
    return [];
  }
  const cards: DrmCard[] = [];
  for (const name of entries.filter((entry) => /^card\d+$/.test(entry)).sort()) {
    const deviceDir = join(sysfsRoot, name, "device");
    const bootVga = (await readNumber(join(deviceDir, "boot_vga"))) === 1;
    const totalBytes = await readNumber(join(deviceDir, "mem_info_vram_total"));
    const usedBytes = await readNumber(join(deviceDir, "mem_info_vram_used"));
    const renderNode = await readRenderNode(deviceDir);
    if (totalBytes > 0) {
      cards.push({
        name,
        bootVga,
        vramTotalMiB: Math.floor(totalBytes / (1024 * 1024)),
        vramUsedMiB: Math.floor(usedBytes / (1024 * 1024)),
        renderNode,
      });
    }
  }
  return cards;
}

/** Pick safe GPU flags for visible Chrome on Linux and log the choice. */
export async function linuxGpuFlags(log: Logger): Promise<string[]> {
  const override = process.env["NERDGENIE_CHROME_GPU"];
  const cards = override ? [] : await readLinuxDrmCards();
  const flags = chooseLinuxGpuFlags(cards, override);
  if (flags.length > 0) {
    log(`using Chrome GPU flags ${flags.join(" ")} to keep the desktop iGPU clear.`);
  }
  return flags;
}

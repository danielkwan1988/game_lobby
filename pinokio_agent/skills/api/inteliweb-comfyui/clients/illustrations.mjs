import { mkdir, readFile, writeFile, copyFile, access } from 'node:fs/promises';
import { join } from 'node:path';
import { parseArgs } from 'node:util';
const { values: args } = parseArgs({ options: { url: { type: 'string' }, checkpoint: { type: 'string' }, jobs: { type: 'string' }, output: { type: 'string' }, publish: { type: 'string' } } });
if (!args.url || !args.checkpoint || !args.jobs || !args.output) throw new Error('--url --checkpoint --jobs --output required');
const jobs = JSON.parse(await readFile(args.jobs, 'utf8'));
await mkdir(args.output, { recursive: true });
if (args.publish) await mkdir(args.publish, { recursive: true });
const request = async (path, body) => {
  const response = await fetch(args.url.replace(/\/$/, '') + path, body ? { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) } : {});
  if (!response.ok) throw new Error(await response.text());
  return response.json();
};
for (const [i, job] of jobs.entries()) {
  const file = `${job.id}.png`, out = join(args.output, file);
  if (!/^[a-z0-9-]+$/.test(job.id)) throw new Error('invalid asset id');
  try { await access(out); if (args.publish) await copyFile(out, join(args.publish, file)); console.log(`Reuse ${file}`); continue; } catch {}
  const text = `${job.prompt}, American comic book illustration, graphic novel art, crisp bold black ink contours, intricate crosshatching, sophisticated cel shading, rich teal and amber color palette, cinematic composition, beautifully detailed, professional board game art, no text, no typography, no watermark`;
  const graph = {
    '1': { class_type: 'CheckpointLoaderSimple', inputs: { ckpt_name: args.checkpoint } },
    '2': { class_type: 'CLIPTextEncode', inputs: { text, clip: ['1', 1] } },
    '3': { class_type: 'CLIPTextEncode', inputs: { text: 'photo, photorealistic, blurry, low resolution, text, letters, logo, watermark, signature, grid, collage, duplicate objects, malformed hands, gore', clip: ['1', 1] } },
    '4': { class_type: 'EmptyLatentImage', inputs: { width: job.width || 512, height: job.height || 640, batch_size: 1 } },
    '5': { class_type: 'KSampler', inputs: { model: ['1', 0], positive: ['2', 0], negative: ['3', 0], latent_image: ['4', 0], seed: job.seed || 2026100900 + i, steps: 26, cfg: 7, sampler_name: 'dpmpp_2m', scheduler: 'karras', denoise: 1 } },
    '6': { class_type: 'VAEDecode', inputs: { samples: ['5', 0], vae: ['1', 2] } },
    '7': { class_type: 'ImageScale', inputs: { image: ['6', 0], upscale_method: 'lanczos', width: job.outputWidth || job.width || 512, height: job.outputHeight || job.height || 640, crop: 'disabled' } },
    '8': { class_type: 'SaveImage', inputs: { images: ['7', 0], filename_prefix: `entropy-comic-${job.id}` } },
  };
  const submitted = await request('/prompt', { prompt: graph, client_id: 'board-game-illustrations' });
  if (!submitted.prompt_id) throw new Error(JSON.stringify(submitted));
  let images;
  for (let attempt = 0; attempt < 600; attempt++) {
    const history = (await request(`/history/${submitted.prompt_id}`))[submitted.prompt_id];
    if (history?.status?.status_str === 'error') throw new Error(JSON.stringify(history.status));
    images = history?.outputs?.['8']?.images;
    if (images?.length) break;
    await new Promise(resolve => setTimeout(resolve, 1000));
  }
  if (!images?.length) throw new Error(`Timeout ${job.id}`);
  const response = await fetch(`${args.url.replace(/\/$/, '')}/view?${new URLSearchParams(images[0])}`);
  if (!response.ok) throw new Error('image download failed');
  await writeFile(out, Buffer.from(await response.arrayBuffer()));
  await writeFile(join(args.output, `${job.id}.json`), JSON.stringify({ ...job, prompt: text, checkpoint: args.checkpoint, seed: job.seed || 2026100900 + i, promptId: submitted.prompt_id }, null, 2));
  if (args.publish) await copyFile(out, join(args.publish, file));
  console.log(`Generated ${i + 1}/${jobs.length}: ${job.id}`);
}

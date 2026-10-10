import { mkdir, writeFile, copyFile } from 'node:fs/promises';
import { join } from 'node:path';
import { parseArgs } from 'node:util';

const { values: args } = parseArgs({ options: { url: { type: 'string' }, checkpoint: { type: 'string' }, output: { type: 'string' }, publish: { type: 'string' } } });
if (!args.url || !args.checkpoint || !args.output) throw new Error('--url --checkpoint --output are required');
const base = args.url.replace(/\/$/, '');
const avatars = [
  ['cat', '小猫', 'Cat', 'a cute orange kitten', 'peach'], ['dog', '小狗', 'Dog', 'a friendly golden puppy', 'sky blue'],
  ['fox', '狐狸', 'Fox', 'a cheerful red fox', 'mint green'], ['panda', '熊猫', 'Panda', 'a smiling giant panda', 'lavender'],
  ['rabbit', '兔子', 'Rabbit', 'a cute white bunny with pink ears', 'pastel pink'], ['penguin', '企鹅', 'Penguin', 'a friendly baby penguin', 'turquoise'],
  ['owl', '猫头鹰', 'Owl', 'a cute round brown owl', 'pale yellow'], ['frog', '青蛙', 'Frog', 'a cheerful green frog', 'light blue'],
  ['bear', '小熊', 'Bear', 'a cute brown teddy bear', 'cream'], ['tiger', '小虎', 'Tiger', 'a cheerful orange tiger cub', 'light green'],
  ['koala', '考拉', 'Koala', 'a friendly fluffy gray koala', 'soft rose'], ['robot', '机器人', 'Robot', 'a cute friendly round turquoise robot', 'light purple'],
];
async function request(path, body) {
  const response = await fetch(base + path, body ? { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) } : {});
  if (!response.ok) throw new Error(`${path}: ${response.status} ${await response.text()}`);
  return response.json();
}
await mkdir(args.output, { recursive: true });
if (args.publish) await mkdir(args.publish, { recursive: true });
const catalog = [], provenance = [];
for (const [i, [id, name, nameEn, subject, color]] of avatars.entries()) {
  const text = `adorable cartoon profile avatar, ${subject}, centered head and shoulders portrait, looking at viewer, friendly smile, charming expressive eyes, soft rounded shapes, clean thick outline, polished colorful 2D illustration, simple solid ${color} background, one single character, square composition, icon design, high quality`;
  const prompt = {
    '1': { class_type: 'CheckpointLoaderSimple', inputs: { ckpt_name: args.checkpoint } },
    '2': { class_type: 'CLIPTextEncode', inputs: { text, clip: ['1', 1] } },
    '3': { class_type: 'CLIPTextEncode', inputs: { text: 'photograph, realistic, scary, angry, text, watermark, letters, signature, multiple characters, grid, collage, blurry, deformed, cropped head', clip: ['1', 1] } },
    '4': { class_type: 'EmptyLatentImage', inputs: { width: 512, height: 512, batch_size: 1 } },
    '5': { class_type: 'KSampler', inputs: { model: ['1', 0], positive: ['2', 0], negative: ['3', 0], latent_image: ['4', 0], seed: 2026100800 + i, steps: 20, cfg: 7, sampler_name: 'dpmpp_2m', scheduler: 'karras', denoise: 1 } },
    '6': { class_type: 'VAEDecode', inputs: { samples: ['5', 0], vae: ['1', 2] } },
    '7': { class_type: 'ImageScale', inputs: { image: ['6', 0], upscale_method: 'lanczos', width: 192, height: 192, crop: 'center' } },
    '8': { class_type: 'SaveImage', inputs: { images: ['7', 0], filename_prefix: `lobby-avatar-${id}` } },
  };
  const submitted = await request('/prompt', { prompt, client_id: 'lobby-avatar-generation' });
  if (!submitted.prompt_id) throw new Error(JSON.stringify(submitted));
  const deadline = Date.now() + 300000;
  let images;
  while (Date.now() < deadline) {
    const history = (await request(`/history/${submitted.prompt_id}`))[submitted.prompt_id];
    if (history?.status?.status_str === 'error') throw new Error(JSON.stringify(history.status));
    images = history?.outputs?.['8']?.images;
    if (images?.length) break;
    await new Promise(resolve => setTimeout(resolve, 1000));
  }
  if (!images?.length) throw new Error(`Timed out: ${id}`);
  const image = await fetch(`${base}/view?${new URLSearchParams(images[0])}`);
  if (!image.ok) throw new Error(`Download failed: ${id}`);
  const file = `${id}.png`;
  await writeFile(join(args.output, file), Buffer.from(await image.arrayBuffer()));
  if (args.publish) await copyFile(join(args.output, file), join(args.publish, file));
  catalog.push({ id, name, nameEn, url: `/avatars/${file}` });
  provenance.push({ id, checkpoint: args.checkpoint, prompt: text, seed: 2026100800 + i, promptId: submitted.prompt_id });
  console.log(`Generated ${i+1}/${avatars.length}: ${id}`);
}
await writeFile(join(args.output, 'catalog.json'), JSON.stringify(catalog, null, 2));
await writeFile(join(args.output, 'generation.json'), JSON.stringify(provenance, null, 2));
if (args.publish) await copyFile(join(args.output, 'catalog.json'), join(args.publish, 'catalog.json'));

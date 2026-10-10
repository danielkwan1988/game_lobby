---
name: api-inteliweb-comfyui
description: Generate and download cartoon avatars through the ComfyUI HTTP graph API.
---

# ComfyUI API

## Clients

`clients/avatars.mjs` generates a sequential set of square avatar images and a catalog.

`clients/illustrations.mjs` generates a sequential batch from `--jobs` JSON. Each job specifies `id`, `prompt`, optional `seed`, `width`, `height`, `outputWidth`, and `outputHeight`. Pass `--url`, `--checkpoint`, `--output` and optional `--publish`; it saves PNGs and per-image provenance and reuses completed output files.

## Operations

- Discover node inputs and installed checkpoints with `GET /object_info/{node}`.
- Submit an API-format node graph using `POST /prompt` with `prompt` and `client_id`.
- Poll `GET /history/{prompt_id}` for completion or execution errors.
- Download `SaveImage` outputs through `GET /view` with `filename`, `subfolder`, and `type`.
- The client uses CheckpointLoaderSimple, CLIPTextEncode, EmptyLatentImage, KSampler, VAEDecode, ImageScale, and SaveImage.

## Runtime Inputs

Pass `--url`, `--checkpoint`, `--output` and optional `--publish`. Select the checkpoint from the running app's node metadata. Output paths are local client paths.

## Outputs

PNG images, `catalog.json`, and generation provenance in `generation.json`. The optional publish directory receives the same avatar catalog and images.

## Notes

Images are generated individually and resized by ImageScale before download. No source filesystem paths or uploads are needed for text-to-image generation.

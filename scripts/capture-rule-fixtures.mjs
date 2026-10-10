import { appendFileSync } from 'node:fs';

export async function load(url, context, nextLoad) {
  const result = await nextLoad(url, context);
  const world = url.endsWith('/upside-down-world/src/engine.js');
  const entropy = url.endsWith('/entropy-war/src/engine.js');
  if (!world && !entropy) return result;
  const name = world ? 'act' : 'transition';
  let source = String(result.source).replace(`export function ${name}(`, `function original_${name}(`);
  source += `\nexport function ${name}(state, action) {
    const before = structuredClone(state);
    let after, ok, result, failure;
    try { result = original_${name}(state, action); after = ${world ? 'state' : 'result'}; ok = ${world ? 'result.ok' : 'true'}; }
    catch(e) { ok=false; after=state; failure=e; }
    if (process.env.RULE_FIXTURES && Object.values(Object.getOwnPropertyDescriptors(action ?? {})).every(d => !d.get)) {
      appendFileSync(process.env.RULE_FIXTURES, JSON.stringify({game:'${world ? 'world' : 'entropy'}',before,action,after,ok})+'\\n');
    }
    if (failure) throw failure;
    return result;
  }\n`;
  source = `import {appendFileSync} from 'node:fs';\n` + source;
  return {...result, source};
}

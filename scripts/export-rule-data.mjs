import { writeFileSync } from 'node:fs';
import { HEROES, EQUIPMENT, normalizeConfig } from '../../upside-down-world/src/engine.js';
import { defaultMap, DEFAULT_CONFIG, ACTIONS, ITEMS, EVENTS } from '../../entropy-war/src/model.js';

writeFileSync(new URL('../../upside-down-world/service/data/world.json', import.meta.url), JSON.stringify({ heroes: HEROES, equipment: EQUIPMENT, config: normalizeConfig() }, null, 2));
writeFileSync(new URL('../../entropy-war/service/data/entropy.json', import.meta.url), JSON.stringify({ map: defaultMap(), config: DEFAULT_CONFIG, actions: ACTIONS, items: ITEMS, events: EVENTS }, null, 2));

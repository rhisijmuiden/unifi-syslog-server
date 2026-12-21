// SPDX-License-Identifier: AGPL-3.0-or-later

// Builds a second stylesheet for old browser engines, such as the Chromium 56
// to 110 of Samsung Tizen signage players (MagicINFO), LG webOS and older
// kiosks. Tailwind CSS 4 output needs Chrome 111+: on older engines cascade
// layers drop every utility, and :where(), oklch() and the translate/scale/
// rotate properties are ignored. Modern browsers keep the original stylesheet
// untouched; a small script in <head> swaps in the legacy one only when the
// engine cannot read oklch() colours.

import { createHash } from 'node:crypto'
import { readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import postcss from 'postcss'
import cascadeLayers from '@csstools/postcss-cascade-layers'
import isPseudoClass from '@csstools/postcss-is-pseudo-class'
import { browserslistToTargets, transform } from 'lightningcss'

// The oldest engine in the list wins, so one entry is enough (Tizen 4).
const TARGETS = browserslistToTargets(['chrome 56', 'safari 11', 'firefox 60'])

/** @property defaults become plain custom properties, set on every element. */
const propertyDefaults = () => ({
  postcssPlugin: 'legacy-property-defaults',
  Once(root) {
    const decls = []
    root.walkAtRules('property', (rule) => {
      let initial
      rule.walkDecls('initial-value', (d) => { initial = d.value })
      if (initial !== undefined) decls.push(postcss.decl({ prop: rule.params.trim(), value: initial }))
      rule.remove()
    })
    // In the first (lowest) cascade layer: unlayered rules would beat every
    // utility that sets one of these properties.
    if (decls.length) root.prepend(postcss.atRule({ name: 'layer', params: 'legacy-defaults', nodes: [postcss.rule({ selector: '*,::before,::after,::backdrop', nodes: decls })] }))
  },
})

/** lightningcss writes colour fallbacks as repeated declarations (hex, then
 *  display-p3, then lab). For a custom property every one of them is valid,
 *  so the last wins and old engines get a lab() colour they cannot paint:
 *  keep the first. Gradients also lose their "in oklab" interpolation. */
const WIDE_GAMUT = /\b(?:ok)?l(?:ab|ch)\(|color\(display-p3/
const customPropertyFallbacks = () => ({
  postcssPlugin: 'legacy-custom-property-fallbacks',
  Rule(rule) {
    const seen = new Set()
    rule.each((d) => {
      if (d.type !== 'decl' || !d.prop.startsWith('--')) return
      if (seen.has(d.prop) && WIDE_GAMUT.test(d.value)) d.remove()
      else seen.add(d.prop)
    })
  },
  Declaration(d) {
    if (d.prop === '--tw-gradient-position') d.value = d.value.replace(/\s+in\s+[a-z-]+(\s+(?:shorter|longer|increasing|decreasing)\s+hue)?\s*$/, '')
  },
})

/** :where() becomes :is(), which the next plugin expands into plain selectors. */
const whereToIs = () => ({
  postcssPlugin: 'legacy-where-to-is',
  Rule(rule) {
    if (rule.selector.includes(':where(')) rule.selector = rule.selector.replaceAll(':where(', ':is(')
  },
})

/** Logical properties (Chrome 87+) also get their left-to-right physical
 *  form; lightningcss only lowers them when the value holds no var(). */
const SIDES = { inline: ['left', 'right'], block: ['top', 'bottom'] }
const EDGE = { 'inline-start': 'left', 'inline-end': 'right', 'block-start': 'top', 'block-end': 'bottom' }
const SIZE = { 'inline-size': 'width', 'block-size': 'height', 'min-inline-size': 'min-width', 'min-block-size': 'min-height', 'max-inline-size': 'max-width', 'max-block-size': 'max-height' }
const logicalProps = () => ({
  postcssPlugin: 'legacy-logical-properties',
  Declaration(d) {
    if (d.prop.startsWith('--')) return
    if (SIZE[d.prop]) { d.cloneBefore({ prop: SIZE[d.prop] }); return }
    // padding-inline-start, border-inline-end-width, inset-block-start ...
    const edge = d.prop.match(/^(padding|margin|scroll-padding|scroll-margin|border|inset)-(inline|block)-(start|end)(-(?:width|style|color))?$/)
    if (edge) {
      const side = EDGE[`${edge[2]}-${edge[3]}`]
      d.cloneBefore({ prop: edge[1] === 'inset' ? side : `${edge[1]}-${side}${edge[4] ?? ''}` })
      return
    }
    // padding-inline: a [b], inset-block: a [b], border-inline-width: a [b] ...
    const pair = d.prop.match(/^(padding|margin|scroll-padding|scroll-margin|border|inset)-(inline|block)(-(?:width|style|color))?$/)
    if (pair) {
      const [a, b = a] = pair[1] === 'border' && !pair[3] ? [d.value] : splitSpaces(d.value)
      const [s1, s2] = SIDES[pair[2]]
      const prop = (side) => (pair[1] === 'inset' ? side : `${pair[1]}-${side}${pair[3] ?? ''}`)
      d.cloneBefore({ prop: prop(s1), value: a })
      d.cloneBefore({ prop: prop(s2), value: b })
    }
  },
})

/** Flex gap needs Chrome 84; the css-compat script sets .no-flex-gap on older
 *  engines, where the children of a flex container get margins instead. */
const flexGapFallback = () => ({
  postcssPlugin: 'legacy-flex-gap',
  Rule(rule) {
    if (rule.selector.includes('no-flex-gap') || !/^\.[^\s,>+~]+$/.test(rule.selector)) return
    // row: margin-left between items of a row (column-gap); col: margin-top
    // between items of a column (row-gap).
    let row, col
    rule.each((d) => {
      if (d.type !== 'decl') return
      if (d.prop === 'gap') { const g = splitSpaces(d.value); col = g[0]; row = g[1] ?? g[0] }
      if (d.prop === 'column-gap') row = d.value
      if (d.prop === 'row-gap') col = d.value
    })
    const out = []
    const sel = rule.selector
    if (row) out.push(postcss.rule({ selector: `.no-flex-gap .flex${sel}:not(.flex-col)>*+*,.no-flex-gap .inline-flex${sel}:not(.flex-col)>*+*`, nodes: [postcss.decl({ prop: 'margin-left', value: row })] }))
    if (col) out.push(postcss.rule({ selector: `.no-flex-gap .flex-col${sel}>*+*`, nodes: [postcss.decl({ prop: 'margin-top', value: col })] }))
    if (out.length) rule.after(out)
  },
})

/** translate/scale/rotate properties also get a transform fallback. */
const individualTransforms = () => ({
  postcssPlugin: 'legacy-individual-transforms',
  Declaration: {
    translate(d) { addTransform(d, 'translate', 2) },
    scale(d) { addTransform(d, 'scale', 2) },
    rotate(d) { addTransform(d, 'rotate', 1) },
  },
})
function addTransform(d, fn, max) {
  if (d.value === 'none' || d.prev()?.prop === 'transform') return
  const parts = splitSpaces(d.value)
  if (!parts.length || parts.length > max) return
  d.cloneBefore({ prop: 'transform', value: `${fn}(${parts.join(',')})` })
}
// Splits on spaces outside parentheses.
function splitSpaces(v) {
  const out = []
  let depth = 0, cur = ''
  for (const c of v.trim()) {
    if (c === '(') depth++
    if (c === ')') depth--
    if (c === ' ' && depth === 0) { if (cur) out.push(cur); cur = '' } else cur += c
  }
  if (cur) out.push(cur)
  return out
}

/** The legacy stylesheet for a Tailwind build. */
export async function legacyCss(code) {
  // 1. Lower nesting, colours, media ranges and the like.
  let css = transform({ filename: 'in.css', code: Buffer.from(code), targets: TARGETS, minify: false }).code.toString()
  // 2. Flatten cascade layers and selectors that need Chrome 88+.
  css = (await postcss([
    propertyDefaults(),
    customPropertyFallbacks(),
    logicalProps(),
    flexGapFallback(),
    whereToIs(),
    cascadeLayers(),
    isPseudoClass({ preserve: false, onComplexSelector: 'warning', onPseudoElement: 'warning' }),
    individualTransforms(),
  ]).process(css, { from: undefined })).css
  // 3. Lower again (the steps above can add nothing new) and minify.
  return transform({ filename: 'in.css', code: Buffer.from(css), targets: TARGETS, minify: true }).code.toString()
}

const hash = (s) => createHash('sha256').update(s).digest('base64url').slice(0, 8)

/** Vite plugin: after the build, adds index-legacy-*.css and css-compat-*.js. */
export default function legacyCssPlugin() {
  let outDir = 'dist'
  return {
    name: 'legacy-css',
    apply: 'build',
    configResolved(c) { outDir = c.build.outDir.startsWith('/') ? c.build.outDir : join(c.root, c.build.outDir) },
    async closeBundle() {
      const htmlPath = join(outDir, 'index.html')
      let html = readFileSync(htmlPath, 'utf8')
      const m = html.match(/<link rel="stylesheet"[^>]*href="(\/assets\/index-[^"]+\.css)"[^>]*>/)
      if (!m) throw new Error('legacy-css: no stylesheet link in index.html')
      const modern = m[1]
      const legacy = await legacyCss(readFileSync(join(outDir, modern), 'utf8'))
      const legacyName = `/assets/index-legacy-${hash(legacy)}.css`
      writeFileSync(join(outDir, legacyName), legacy)
      // oklch() is the newest feature the stylesheet relies on (Chrome 111).
      const js = `(function(){try{if(window.CSS&&CSS.supports&&CSS.supports('color','oklch(0% 0 0)'))return}catch(e){}` +
        `var h=document.documentElement;h.className+=' legacy';` +
        // Flex gap (Chrome 84) cannot be feature-tested in CSS.
        `var f=document.createElement('div');f.style.cssText='display:flex;flex-direction:column;row-gap:1px;position:absolute';` +
        `f.appendChild(document.createElement('div'));f.appendChild(document.createElement('div'));h.appendChild(f);` +
        `if(f.scrollHeight!==1)h.className+=' no-flex-gap';h.removeChild(f);` +
        `document.write('<link rel="stylesheet" href="${legacyName}">');` +
        `var l=document.querySelector('link[href="${modern}"]');if(l)l.parentNode.removeChild(l)})();`
      const jsName = `/assets/css-compat-${hash(js)}.js`
      writeFileSync(join(outDir, jsName), js)
      // Right after the modern link: the script runs before the first paint,
      // so old engines never show the half-read modern stylesheet.
      html = html.replace(m[0], `${m[0]}\n    <script src="${jsName}"></script>`)
      writeFileSync(htmlPath, html)
    },
  }
}

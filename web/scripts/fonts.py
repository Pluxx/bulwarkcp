"""Cuts the Noto fonts down to what the panel shows. Called by bin/fonts with the commit of google/fonts to use."""
import json, pathlib, sys, urllib.parse, urllib.request
from fontTools import subset
from fontTools.ttLib import TTFont
from fontTools.varLib import instancer

COMMIT = sys.argv[1]
CACHE, OUT, LOCALES = (pathlib.Path(p) for p in ('build/noto', 'web/src/lib/fonts', 'web/src/lib/i18n/locales'))
LATIN = 'U+0000-00FF,U+0131,U+0152-0153,U+02BB-02BC,U+02C6,U+02DA,U+02DC,U+0304,U+0308,U+0329,U+2000-206F,U+20AC,U+2122,U+2190-2193,U+2212,U+2215,U+2260,U+2264-2265,U+FEFF,U+FFFD'
LATIN_EXT = 'U+0100-0130,U+0132-0151,U+0154-02BA,U+02BD-02C5,U+02C7-02CC,U+02CE-02D7,U+02DD-02FF,U+0370-03FF,U+1E00-1E9F,U+1EF2-1EFF,U+20A0-20AB,U+20AD-20C0,U+2113'
CYRILLIC = 'U+0301,U+0400-045F,U+0490-0491,U+04B0-04B1,U+2116'
ARABIC = 'U+0600-06FF'


def source(folder, name):
    file = CACHE / f'{COMMIT[:12]}-{name}'
    if not file.exists():
        url = f'https://raw.githubusercontent.com/google/fonts/{COMMIT}/ofl/{folder}/{urllib.parse.quote(name)}'
        file.write_bytes(urllib.request.urlopen(url, timeout=120).read())
    return file


def codes(ranges):
    for part in ranges.replace('U+', '').split(','):
        first, _, last = part.partition('-')
        yield from range(int(first, 16), int(last or first, 16) + 1)


def make(folder, name, target, wanted):
    font = TTFont(source(folder, name))
    has = set(font.getBestCmap())
    options = subset.Options(flavor='woff2', hinting=False, name_IDs=[0, 1, 2, 13, 14])
    cutter = subset.Subsetter(options)
    cutter.populate(unicodes=wanted)
    cutter.subset(font)
    axes = {axis.axisTag for axis in font['fvar'].axes}
    font = instancer.instantiateVariableFont(font, {'wght': (400, 700), **({'wdth': 100} if 'wdth' in axes else {})})
    font.flavor = 'woff2'
    font.save(OUT / target)
    print(f'{target}: {(OUT / target).stat().st_size / 1024:.0f} kB, {len(set(wanted) & has)} characters')
    return has


for folder, name, short in (('notosans', 'NotoSans[wdth,wght].ttf', 'noto-sans'), ('notosansmono', 'NotoSansMono[wdth,wght].ttf', 'noto-mono')):
    for part, ranges in (('latin', LATIN), ('latin-ext', LATIN_EXT), ('cyrillic', CYRILLIC)):
        make(folder, name, f'{short}-{part}.woff2', list(codes(ranges)))
make('notosansarabic', 'NotoSansArabic[wdth,wght].ttf', 'noto-sans-arabic.woff2', list(codes(ARABIC)))

# These alphabets have thousands of characters: only the ones the translation uses. Others come from the reader's system.
covered = {}
for language, folder, name, extra in (
    ('ja', 'notosansjp', 'NotoSansJP[wght].ttf', range(0x3040, 0x3100)),
    ('ko', 'notosanskr', 'NotoSansKR[wght].ttf', ()),
    ('zh', 'notosanssc', 'NotoSansSC[wght].ttf', ()),
):
    used = {ord(c) for c in (LOCALES / f'{language}.json').read_text() if ord(c) >= 0x2E80} | set(extra) | set(range(0x3000, 0x3012))
    has = make(folder, name, f'noto-sans-{language}.woff2', sorted(used))
    covered[language] = ''.join(chr(c) for c in sorted(used & has))
(OUT / 'covered.json').write_text(json.dumps(covered, ensure_ascii=False, indent=1) + '\n')

"""Convert OpenSpy's Gamemaster SQL dumps into internal/catalog/{games,groups}.tsv.

Usage: python3 -I tools/convert_catalog.py a.sql,b.sql games.tsv groups.tsv
"""
import re, sys
src, out_games, out_groups = sys.argv[1], sys.argv[2], sys.argv[3]

def tuples(text):
    """Yield tuples of values from VALUES (...),(...) lists in MySQL dumps."""
    i, n = 0, len(text)
    while i < n:
        if text[i] != '(':
            i += 1; continue
        i += 1; vals = []; cur = None
        while i < n:
            c = text[i]
            if c in ' \n\r\t':
                i += 1; continue
            if c in "'\"":
                q = c; i += 1; buf = []
                while i < n:
                    c = text[i]
                    if c == '\\':
                        nx = text[i+1]
                        buf.append({'n':'\n','t':'\t','r':'\r','0':'\0'}.get(nx, nx)); i += 2; continue
                    if c == q:
                        if i+1 < n and text[i+1] == q: buf.append(q); i += 2; continue
                        i += 1; break
                    buf.append(c); i += 1
                vals.append(''.join(buf)); continue
            if c == ',':
                i += 1; continue
            if c == ')':
                i += 1; yield vals; break
            m = re.match(r'[-0-9A-Za-z_.]+', text[i:])
            vals.append(m.group(0)); i += len(m.group(0))

games, groups = {}, {}
for path in src.split(','):
    raw = open(path, 'rb').read()
    try: text = raw.decode('utf-8')
    except UnicodeDecodeError: text = raw.decode('cp1252')
    for stmt in re.finditer(r'INSERT INTO\s+(\S+?)\s*(\([^)]*\))?\s*VALUES\s*(.*?);\s*$', text, re.S | re.M):
        table = stmt.group(1).strip('`').split('.')[-1].strip('`')
        cols = [c.strip(' `') for c in stmt.group(2)[1:-1].split(',')] if stmt.group(2) else None
        for vals in tuples(stmt.group(3)):
            if table == 'games':
                cols_ = cols or ['id','gamename','secretkey','description','queryport','backendflags','disabledservices','keylist','keytypelist']
                row = dict(zip(cols_, vals)); games[int(row['id'])] = row
            elif table == 'grouplist':
                cols_ = cols or ['gameid','groupid','maxwaiting','name','other']
                row = dict(zip(cols_, vals)); groups[int(row['groupid'])] = row

def clean(s):
    assert '\t' not in s and '\n' not in s, s
    return s
# Games OpenSpy marked unavailable that ReOpenedSpy serves (see docs/upstream.md).
ENABLED = {'coldwinter'}
with open(out_games, 'w', encoding='utf-8') as f:
    f.write('# id\tgamename\tsecretkey\tqueryport\tbackendflags\tdisabledservices\tdescription\tkeylist\tkeytypelist\n')
    for gid in sorted(games):
        r = games[gid]
        if r['gamename'] in ENABLED:
            r['disabledservices'] = 0
        for k in ('keylist','keytypelist'):
            v = r[k]
            if '\\' in v and '\0' in v:
                v = r[k] = v.replace('\\\0', '\\0')  # game 2991: "\\\0" in the dump
            if v and '\\' not in v:
                # Game 1401's dump row lost its backslashes; rebuild the default keylist.
                d = ['country','gamemode','gametype','gamever','hostname','mapname','maxplayers','numplayers','password']
                if v.replace('\n','n') == ''.join(d): r[k] = ''.join('\\'+x for x in d)
                elif set(v) <= {'\0', '1'}: r[k] = ''.join('\\0' if c == '\0' else '\\1' for c in v)
                else: raise SystemExit('unrepairable %s %r' % (gid, v))
        f.write('\t'.join(clean(str(x)) for x in (gid, r['gamename'], r['secretkey'], r['queryport'], r['backendflags'], r['disabledservices'], r['description'].strip(), r['keylist'], r['keytypelist'])) + '\n')
with open(out_groups, 'w', encoding='utf-8') as f:
    f.write('# groupid\tgameid\tmaxwaiting\tname\tother\n')
    for gid in sorted(groups):
        r = groups[gid]
        if gid == 2387 and '\\' not in r['other']:
            # The thps_lobbies_tmp.sql row was written with single backslashes.
            r['other'] = '\\maxplayers\\1000\\minrating\\0\\maxrating\\100000'
        f.write('\t'.join(clean(str(x)) for x in (gid, r['gameid'], r['maxwaiting'], r['name'], r['other'])) + '\n')
print(len(games), 'games', len(groups), 'groups')

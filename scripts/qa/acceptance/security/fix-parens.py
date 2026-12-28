import re, io
p = r'E:\Workspace\omni-console\scripts\qa\acceptance\security\run-security-20261225.mjs'
lines = open(p, encoding='utf-8').read().splitlines(keepends=True)
for i, line in enumerate(lines, 1):
    if 'call(' not in line:
        continue
    bal = 0
    instr = None
    esc = False
    for ch in line:
        if instr:
            if esc: esc = False
            elif ch == '\\': esc = True
            elif ch == instr: instr = None
        else:
            if ch in ("'", '"', '`'): instr = ch
            elif ch == '(': bal += 1
            elif ch == ')': bal -= 1
    if bal != 0:
        print(i, bal, line.rstrip()[:160])

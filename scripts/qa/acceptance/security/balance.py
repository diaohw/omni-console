import sys
p = r'E:\Workspace\omni-console\scripts\qa\acceptance\security\run-security-20261225.mjs'
src = open(p, encoding='utf-8').read()
i = 0
n = len(src)
stack = []
line = 1
state = None  # None, "'", '"', '`', 'line-comment', 'block-comment'
esc = False
pairs = {')':'(', '}':'{', ']':'['}
openers = set('({[')
closers = set(')}]')
while i < n:
    ch = src[i]
    nxt = src[i+1] if i+1 < n else ''
    if ch == '\n':
        line += 1
        if state == 'line-comment': state = None
        i += 1; continue
    if state == 'block-comment':
        if ch == '*' and nxt == '/': state = None; i += 2; continue
        i += 1; continue
    if state == 'line-comment':
        i += 1; continue
    if state == "'" or state == '"' or state == '`':
        if esc: esc = False
        elif ch == '\\': esc = True
        elif ch == state: state = None
        i += 1; continue
    # code
    if ch == '/' and nxt == '/': state = 'line-comment'; i += 2; continue
    if ch == '/' and nxt == '*': state = 'block-comment'; i += 2; continue
    if ch in ("'", '"', '`'): state = ch; i += 1; continue
    if ch in openers:
        stack.append((ch, line))
    elif ch in closers:
        if not stack or stack[-1][0] != pairs[ch]:
            print('MISMATCH close', ch, 'line', line, 'stack top', stack[-1] if stack else None)
            sys.exit(1)
        stack.pop()
    i += 1
print('final stack:', stack)
print('final state:', state)

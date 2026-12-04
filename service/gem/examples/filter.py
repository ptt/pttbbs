#!/usr/bin/env python3
# An example filter for gem.ctl convert-plan -filter (see RUNBOOK.md):
# replaces OLD with NEW in every content, in the encoding of the database.
#
#   gem.ctl convert-plan -filter 'examples/filter.py OLD NEW' <backup> <patch>
import struct
import sys

enc = 'big5' if __import__('os').environ.get('GEM_ENCODING') == 'big5' else 'utf-8'
old, new = (s.encode(enc, 'replace') for s in sys.argv[1:3])
inp, out = sys.stdin.buffer, sys.stdout.buffer

while True:
    head = inp.read(4)
    if len(head) < 4:
        break  # end of the contents
    data = inp.read(struct.unpack('>I', head)[0])
    if old in data:
        data = data.replace(old, new)
        out.write(b'\x01' + struct.pack('>I', len(data)) + data)
    else:
        out.write(b'\x00')
    out.flush()

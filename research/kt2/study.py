"""Generate two matched synthetic tasks, or score measurements. Python 3.9+."""
import csv, json, statistics, sys
from pathlib import Path
from datetime import datetime, timedelta, timezone

root = Path(__file__).resolve().parent
if len(sys.argv) == 1:
    for label, item, delay, reason in [('A','blue',37,'quota exceeded'),('B','green',43,'permission denied')]:
        addr = 'demo_vm.' + item
        with (root / (label+'.log')).open('w',encoding='utf8') as f:
            for i in range(1200):
                stamp = datetime(2026,1,1,tzinfo=timezone.utc)+timedelta(seconds=i)
                row = {'@timestamp':stamp.isoformat(), '@level':'info','@message':f'polling demo_vm.node_{i%71} step {i}', 'type':'log'}
                start = 412 if label=='A' else 738
                if i in (start, start+delay):
                    row.update(type='apply_start' if i==start else 'apply_errored',
                               hook={'resource':{'addr':addr},'action':'create'})
                    row['@message']=addr+(' creating' if i==start else ' failed')
                elif i == start+delay+1:
                    row.update(type='diagnostic',diagnostic={'address':addr,'severity':'error','summary':reason})
                    row['@level']='error'
                    row['@message']=addr+' '+reason
                elif i%103==0:
                    row['@level']='warn'
                    row['@message']='retry demo_vm.node_'+str(i)
                print(json.dumps(row),file=f)
    sys.exit()
import math
rows = list(csv.DictReader(open(sys.argv[1], encoding='utf-8-sig')))
if not rows:
    sys.exit('Нет наблюдений. Экономия не определена.')
pairs = {}
for r in rows:
    key = r['participant'].strip()
    mode = r['method']
    sec = float(r['seconds'])
    if (not key or mode not in ('manual','tool') or mode in pairs.setdefault(key,{})
        or r['case'] not in ('A','B') or r['correct'] not in ('0','1')
        or not math.isfinite(sec) or sec<=0):
        sys.exit('Некорректная запись или дубль')
    pairs[key][mode] = (sec, r['correct']=='1', r['case'])
deltas=[]
for pair in pairs.values():
    if len(pair)!=2 or pair['manual'][2]==pair['tool'][2]:
        sys.exit('Нужны два разных сценария на участника')
    a,b=pair['manual'],pair['tool']
    if a[1] and b[1]:
        deltas.append(a[0]-b[0])
for mode in ('manual','tool'):
    print(mode, 'верных',sum(p[mode][1] for p in pairs.values()),'из',len(pairs))
print('Корректных пар',len(deltas))
if deltas:
    print('Медиана разности, с',statistics.median(deltas))
    print('Средняя разность, с',statistics.mean(deltas))

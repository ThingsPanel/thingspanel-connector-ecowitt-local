import json,sys,time
from urllib.request import urlopen
from urllib.parse import urlencode
phase=sys.argv[1]
for i in range(60):
    try:
        with urlopen('http://ecowitt-local:9001/health',timeout=2) as r:
            if json.load(r)['serviceIdentifier']=='ecowitt-local':break
    except OSError:time.sleep(.5)
else:raise RuntimeError('connector not ready')
v={'base_url':'http://172.31.224.11' if phase=='denied' else 'http://172.31.224.10','station_id':'test-station'}
if phase=='bad-port':v['base_url']='http://172.31.224.10:81'
q=urlencode({'voucher':json.dumps(v),'page':1,'page_size':100})
with urlopen('http://ecowitt-local:9001/api/v1/plugin/device/list?'+q,timeout=25) as r:obj=json.load(r)
if phase in ('denied','bad-port','unavailable'):
    assert obj.get('code')!=200
    print('PASS',phase,'rejected')
    sys.exit(0)
assert obj.get('code')==200,obj.get('code')
d=obj['data'];assert d['total']==10 and len(d['list'])==10,d
items={}
for item in d['list']:
    pc=json.loads(item['protocol_config']);data=json.loads(item['additional_info'])
    items[pc['remote_id']]=[pc['device_number'],data['value'],data['observed_at']]
assert set(items)=={'test-station/outdoor','test-station/indoor'}|{'test-station/ch-'+str(i) for i in range(1,9)}
out=items['test-station/outdoor'][1]
assert out['outdoor_temperature_c']==20 and out['daily_rain_mm']==25.4 and out['piezo_daily_rain_mm']==50.8,out
indoor=items['test-station/indoor'][1]
assert indoor['temperature_c']==20 and indoor['humidity_pct']==67,indoor
import pathlib
p=pathlib.Path('/lab/identity.json')
if phase=='ready':p.write_text(json.dumps(items))
elif phase=='cached':assert json.loads(p.read_text())==items
else:
    original=json.loads(p.read_text())
    assert all(v[:2]==original[k][:2] and v[2]!=original[k][2] for k,v in items.items())
print('PASS',phase,'ten exact sensor identities, units, and observation timestamps')

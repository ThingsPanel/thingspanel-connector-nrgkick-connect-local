"""Synthetic fixture and exact readback model, one authorized legacy MAC."""
import os,json,hashlib
from pathlib import Path
from datetime import datetime
MAC='02:00:00:00:00:31'
KINDS=('legacy',)
EXPECTED={'legacy':{
 'baseline':{'charging':True,'power_w':2150,'total_energy_kwh':20.5,'current_l1_a':9.3,'current_l2_a':0,'current_l3_a':0,
             'power_l1_w':2150,'power_l2_w':0,'power_l3_w':0,'voltage_l1_v':231,'voltage_l2_v':0,'voltage_l3_v':0,'frequency_hz':50,'temperature_c':22},
 'recovery':{'charging':False,'power_w':0,'total_energy_kwh':20.7,'current_l1_a':0,'current_l2_a':0,'current_l3_a':0,
             'power_l1_w':0,'power_l2_w':0,'power_l3_w':0,'voltage_l1_v':230,'voltage_l2_v':0,'voltage_l3_v':0,'frequency_hz':50,'temperature_c':23}
}}
def voucher_for(kind):
    assert kind=='legacy'
    return json.dumps({'nrgkick_config':{'gateway_url':'http://172.31.219.240:18081','bt_mac':MAC,'interval_seconds':10,'timeout_seconds':5,'max_age_seconds':180}},separators=(',',':'))
def number_for(kind):
    assert kind=='legacy'
    return 'nrgkick-'+hashlib.sha256(('nrgkick-connect\0'+MAC).encode()).hexdigest()[:24]
def phase_write(phase):
    assert phase in ('baseline','recovery')
    p=Path(os.environ['TP819_LAB_DIR']).parent/'private'/'fixture'/'state.json'
    tmp=p.with_name('state.tmp')
    assert p.is_file() and not tmp.exists()
    tmp.write_text(json.dumps({'phase':phase}));tmp.chmod(0o444);tmp.replace(p)
def model_fields(kind):
    for k,v in EXPECTED[kind]['baseline'].items():
        unit='kWh' if k.endswith('_kwh') else 'W' if k.endswith('_w') else 'V' if k.endswith('_v') else 'A' if k.endswith('_a') else 'Hz' if k.endswith('_hz') else 'C' if k.endswith('_c') else ''
        yield {'data_identifier':k,'data_name':k,'unit':unit,'data_type':'Boolean' if isinstance(v,bool) else 'Number','read_write_flag':'R','description':'Synthetic P031 fixture'}
def parse_ts(x):
    if isinstance(x,bool):raise ValueError('invalid timestamp')
    if isinstance(x,(int,float)):return float(x)/1000 if abs(x)>1e11 else float(x)
    try:return parse_ts(float(x))
    except ValueError:
        d=datetime.fromisoformat(x.replace('Z','+00:00'))
        if d.tzinfo is None:raise ValueError('missing timezone')
        return d.timestamp()

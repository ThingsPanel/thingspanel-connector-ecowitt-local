import json,time
from http.server import ThreadingHTTPServer,BaseHTTPRequestHandler
class H(BaseHTTPRequestHandler):
    def do_GET(self):
        print('SYNTHETIC_ECOWITT_REQUEST',self.path,flush=True)
        if self.path not in ('/get_livedata_info','/get_livedata_info?'): self.send_error(404);return
        obj={"common_list":[{"id":"0x02","val":"20","unit":"C"}],"ch_aisle":[{"channel":str(i),"temp":"22","unit":"C","humidity":"45%"} for i in range(1,9)],"wh25":[{"intemp":"68","unit":"F","inhum":"67%","abs":"29.32 inHg","rel":"1000 hPa"}],"rain":[{"id":"0x10","val":"1.00 in"}],"piezoRain":[{"id":"0x10","val":"2.00 in"}]}
        raw=json.dumps(obj).encode();self.send_response(200);self.send_header('Content-Type','application/json');self.send_header('Content-Length',str(len(raw)));self.end_headers();self.wfile.write(raw)
ThreadingHTTPServer(('0.0.0.0',80),H).serve_forever()

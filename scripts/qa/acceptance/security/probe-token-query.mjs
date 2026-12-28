import http from 'node:http';
const HOST='127.0.0.1', PORT=18002;
function req(method, path, headers={}, body) {
  return new Promise((res) => {
    const h={...headers};
    let payload;
    if (body!==undefined){ payload=Buffer.from(JSON.stringify(body)); h['Content-Type']='application/json'; }
    const r=http.request({host:HOST,port:PORT,method,path,headers:h,timeout:8000},(rs)=>{
      const c=[]; rs.on('data',x=>c.push(x)); rs.on('end',()=>res({status:rs.statusCode,body:Buffer.concat(c).toString()}));
    });
    r.on('error',e=>res({error:String(e)})); r.on('timeout',()=>r.destroy());
    if(payload)r.write(payload); r.end();
  });
}
const login=await req('POST','/api/auth/login',{},{username:'qaadmin',password:'QaAdmin#2026!Strong'});
const tok=JSON.parse(login.body).token;
console.log('login ok, token len', tok.length);
const conns=await req('GET','/api/connections',{Authorization:'Bearer '+tok});
const list=JSON.parse(conns.body); const rw=list[0].id;
const enc={Upgrade:'websocket',Connection:'Upgrade','Sec-WebSocket-Version':'13','Sec-WebSocket-Key':'cWFzZWMtdGVzdC1vbmx5'};
const cases=[
  ['GET','/api/auth/me?token='+encodeURIComponent(tok),{},'neg /me'],
  ['GET','/api/connections?token='+encodeURIComponent(tok),{},'neg /connections'],
  ['GET','/ws/terminal/'+rw+'?token='+encodeURIComponent(tok),enc,'pos WS'],
  ['GET','/api/database/'+rw+'/transfer/progress?token='+encodeURIComponent(tok),{Accept:'text/event-stream'},'pos SSE'],
  ['GET','/api/ssh/'+rw+'/download?token='+encodeURIComponent(tok),{},'pos download'],
];
for (const [m,p,h,label] of cases){ const r=await req(m,p,h); console.log(label,'=>',r.status, r.body.slice(0,60)); }

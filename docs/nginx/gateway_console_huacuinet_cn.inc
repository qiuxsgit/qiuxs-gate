server {
    listen 80;
    server_name gateway.console.huacuinet.cn;
    access_log /var/log/nginx/brief_access.log svc_brief;
    error_log /dev/null crit;
    return 308 https://$host$request_uri;
}

server {
    listen 443 ssl;
    server_name gateway.console.huacuinet.cn;
    include /etc/nginx/conf.d/locations/huacuinet-prod/tls.inc;
    include /etc/nginx/conf.d/locations/huacuinet-prod/proxy.inc;
    client_max_body_size 2m;
    proxy_next_upstream_tries 2;
    add_header Referrer-Policy no-referrer always;
    add_header Content-Security-Policy "default-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'" always;

    location = /mcp {
        proxy_buffering off;
        proxy_next_upstream off;
        proxy_read_timeout 100s;
        gzip off;
        proxy_pass http://qiuxs_gate_admin;
    }
    location /api/ { proxy_pass http://qiuxs_gate_admin; }
    location = /healthz { proxy_pass http://qiuxs_gate_admin; }

    root /web/deploy/qiuxs-gate-console;
    location /assets/ { try_files $uri =404; }
    location / {
        expires -1;
        try_files $uri /index.html =503;
    }
}

# Use only disposable containers. Images must already be built.
param([string]$Prefix = "hub-", [string]$Tag = "latest")
$ErrorActionPreference = "Stop"
$id = "hub-check-" + [guid]::NewGuid().ToString("N").Substring(0,10)
$pg = "$id-pg"
$mq = "$id-mq"
$db = @("--network",$id,"-e","PGHOST=$pg","-e","PGDATABASE=postgres","-e","PGUSER=postgres","-e","PGPASSWORD=test","-e","PGSSLMODE=disable")
function Invoke-DockerCheck {
    docker @args
    if ($LASTEXITCODE) { throw "Docker check failed at $($args[0])" }
}
function Wait-HubProbe($name,$port,$path="ready",$expected=200) {
    for ($i=0; $i -lt 60; $i++) {
        $result = docker exec $name sh -c "wget -S -O /dev/null http://127.0.0.1:$port/health/$path 2>&1" | Out-String
        if ($result.Contains(" $expected ")) { return }
        Start-Sleep 1
    }
    throw "$name $path expected $expected"
}
function Start-HubPair($slot) {
    Invoke-DockerCheck run -d --name "$id-api$slot" @db --read-only --cap-drop ALL -e WEBHOOK_KEY=12345678901234567890123456789012 "${Prefix}api:$Tag"
    Invoke-DockerCheck run -d --name "$id-worker$slot" @db --read-only --cap-drop ALL -e "AMQP_URL=amqp://hub:test@$mq/" "${Prefix}worker:$Tag"
    Wait-HubProbe "$id-api$slot" 8080
    Wait-HubProbe "$id-worker$slot" 9091
}
function Stop-HubPair($slot) {
    foreach ($name in "$id-api$slot","$id-worker$slot") {
        Invoke-DockerCheck stop -t 15 $name
        if ((Invoke-DockerCheck wait $name) -ne "0") { throw "$name failed shutdown" }
    }
}
Invoke-DockerCheck network create $id
try {
    Invoke-DockerCheck run -d --name $pg --network $id -e POSTGRES_PASSWORD=test postgres:16-alpine
    Invoke-DockerCheck run -d --name $mq --network $id -e RABBITMQ_DEFAULT_USER=hub -e RABBITMQ_DEFAULT_PASS=test rabbitmq:4-alpine
    Invoke-DockerCheck exec $pg sh -ec 'until pg_isready -h 127.0.0.1 -U postgres; do sleep 1; done'
    1..2 | ForEach-Object { Invoke-DockerCheck run --rm @db "${Prefix}migrate:$Tag" }
    Start-HubPair 1
    Start-HubPair 2
    @'
INSERT INTO integrations(name,provider,webhook_secret,status) VALUES('test','test','x','active');
WITH batch AS (
 INSERT INTO events(integration_id,provider_event_id,event_type,payload)
 SELECT 1,i::text,'sample',jsonb_build_object('id',i::text,'type','sample','data','{}'::jsonb)
 FROM generate_series(1,200) i RETURNING id
)
INSERT INTO outbox_messages(event_id) SELECT id FROM batch;
'@ | docker exec -i $pg psql -U postgres -v ON_ERROR_STOP=1
    if ($LASTEXITCODE) { throw "seed failed" }
    Stop-HubPair 1
    Wait-HubProbe "$id-api2" 8080
    for ($i=0; $i -lt 60; $i++) {
        $count = Invoke-DockerCheck exec $pg psql -U postgres -Atc "SELECT count(*) FROM events WHERE status='processed'"
        if ($count -eq "200") { break }
        Start-Sleep 1
    }
    if ($count -ne "200") { throw "only $count events processed" }
    Invoke-DockerCheck stop $mq
    Wait-HubProbe "$id-worker2" 9091 ready 503
    Wait-HubProbe "$id-worker2" 9091 live
    Wait-HubProbe "$id-api2" 8080
    Invoke-DockerCheck start $mq
    Wait-HubProbe "$id-worker2" 9091
    Stop-HubPair 2
    Invoke-DockerCheck exec $pg pg_dump -U postgres -Fc -f /tmp/check.dump postgres
    Invoke-DockerCheck exec $pg createdb -U postgres restored
    Invoke-DockerCheck exec $pg pg_restore -U postgres -d restored --exit-on-error /tmp/check.dump
    if ((Invoke-DockerCheck exec $pg psql -U postgres -d restored -Atc "SELECT count(*) FROM events WHERE status='processed'") -ne "200") { throw "restore failed" }
    Write-Output "Release checks passed"
} finally {
    docker rm -fv "$id-api1" "$id-api2" "$id-worker1" "$id-worker2" $pg $mq
    docker network rm $id
}

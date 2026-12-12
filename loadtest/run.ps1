param(
  [ValidateSet("throughput", "atomicity")]
  [string]$Test = "throughput"
)

$ErrorActionPreference = "Stop"
$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$resultsPath = Join-Path $repoRoot "loadtest\results"
New-Item -ItemType Directory -Force -Path $resultsPath | Out-Null

if (-not $env:ADMIN_API_TOKEN -and (Test-Path (Join-Path $repoRoot ".env"))) {
  $env:ADMIN_API_TOKEN = ((Get-Content (Join-Path $repoRoot ".env") | Where-Object { $_ -match "^ADMIN_API_TOKEN=" } | Select-Object -First 1) -replace "^ADMIN_API_TOKEN=", "")
}
if (-not $env:ADMIN_API_TOKEN) {
  throw "Set ADMIN_API_TOKEN or add it to .env before running k6."
}

$targetUrls = if ($env:TARGET_URLS) { $env:TARGET_URLS } else { "http://gateway-1:8080" }
$adminUrl = if ($env:ADMIN_URL) { $env:ADMIN_URL } else { "http://admin:8081" }
$stamp = (Get-Date).ToUniversalTime().ToString("yyyyMMddTHHmmssZ")
$resultFile = "$Test-$stamp.json"
$composeFile = Join-Path $repoRoot "deployments\docker-compose.yml"

Write-Host "Running $Test with targets: $targetUrls"
docker compose --env-file (Join-Path $repoRoot ".env") -f $composeFile `
  --profile cluster --profile management --profile loadtest run --rm `
  -e "ADMIN_URL=$adminUrl" -e "TARGET_URLS=$targetUrls" `
  k6 run "--summary-export=/results/$resultFile" "/scripts/$Test.js"
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
Write-Host "Saved result: $resultsPath\$resultFile"

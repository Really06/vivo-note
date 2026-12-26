# 统计某进程及其全部子进程的内存。用法：powershell -File mem.ps1 VivoNote.exe
param([string]$Name = 'VivoNote.exe')
$all = Get-CimInstance Win32_Process
$ids = @($all | Where-Object Name -eq $Name | ForEach-Object ProcessId)
do { $n = $ids.Count; $ids = @($ids + ($all | Where-Object { $ids -contains $_.ParentProcessId } | ForEach-Object ProcessId) | Select-Object -Unique) } while ($ids.Count -gt $n)
$p = Get-Process -Id $ids -ErrorAction SilentlyContinue
foreach ($x in $p) { $c = ($all | Where-Object ProcessId -eq $x.Id).CommandLine; $t = if ($c -match '--type=(\S+)') { $matches[1] } else { 'main' }; '{0,6} {1,-20} {2,-12} WS {3,4} MB  Private {4,4} MB' -f $x.Id, $x.ProcessName, $t, [int]($x.WorkingSet64/1MB), [int]($x.PrivateMemorySize64/1MB) }
'TOTAL WS {0} MB  Private {1} MB' -f [int](($p | Measure-Object WorkingSet64 -Sum).Sum/1MB), [int](($p | Measure-Object PrivateMemorySize64 -Sum).Sum/1MB)

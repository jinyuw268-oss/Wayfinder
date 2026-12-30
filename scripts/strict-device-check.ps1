[CmdletBinding()]
param(
    [ValidatePattern('^[A-Za-z0-9_-]{32}$')][string]$RunId,
    [ValidatePattern('^[a-f0-9]{32}$')][string]$TargetId,
    [string]$RoundFile,
    [string]$ExpectedGateway,
    [string[]]$ExpectedDns = @(),
    [string]$ReportPath,
    [switch]$ControlledRound,
    [switch]$SyntheticExample,
    [switch]$UseLocalBaseline,
    [switch]$UseLiveIntake,
    [switch]$OfflineReport
)
# Passive by default. Controlled mode requires explicit consent. No
# persistent system changes, credentials, or claims of identity or acceptance.
# Controlled mode only reads a separately provisioned administrator-owned
# profile. The command line/report/browser cannot supply a URL or a command.
function Get-WfControlledProfile {
    $path = 'Registry::HKEY_LOCAL_MACHINE\SOFTWARE\Wayfinder\StrictCheck\Controlled'
    $acl = Get-Acl -LiteralPath $path -ErrorAction Stop
    $owner = $acl.GetOwner([Security.Principal.SecurityIdentifier]).Value
    $admins = @('S-1-5-18','S-1-5-32-544')
    if ($owner -notin $admins) { throw 'The fixed profile is not owned by an administrator.' }
    $writeMask = [int][Security.AccessControl.RegistryRights]::SetValue -bor [int][Security.AccessControl.RegistryRights]::CreateSubKey -bor [int][Security.AccessControl.RegistryRights]::ChangePermissions -bor [int][Security.AccessControl.RegistryRights]::TakeOwnership -bor [int][Security.AccessControl.RegistryRights]::Delete
    foreach ($ace in $acl.GetAccessRules($true,$true,[Security.Principal.SecurityIdentifier])) {
        if ($ace.AccessControlType -eq 'Allow' -and (([int]$ace.RegistryRights -band $writeMask) -ne 0) -and $ace.IdentityReference.Value -notin $admins) { throw 'The fixed profile permits non-administrator changes.' }
    }
    $hostName = (Get-ItemProperty -LiteralPath $path -Name EndpointHost -ErrorAction Stop).EndpointHost
    if ($hostName -isnot [string] -or $hostName.Length -gt 180 -or $hostName -cnotmatch '^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$') { throw 'Invalid fixed controlled endpoint.' }
    $props=Get-ItemProperty -LiteralPath $path -ErrorAction Stop
    $profile=@{Host=$hostName;UDP=$null;IPv6=$null}
    if ($null -ne $props.UDPAddress -or $null -ne $props.UDPPort) {
        $profile.UDP=Convert-WfFixedPeer $props.UDPAddress 'InterNetwork' $props.UDPPort
    }
    if ($null -ne $props.IPv6Address -or $null -ne $props.IPv6Port) {
        $profile.IPv6=Convert-WfFixedPeer $props.IPv6Address 'InterNetworkV6' $props.IPv6Port
    }
    return $profile
}

# Administrator-provisioned, optional read-only baseline. Never taken from the ticket.
function Get-WfLocalBaseline {
    $root = 'Registry::HKEY_LOCAL_MACHINE\SOFTWARE'
    $paths = @($root, "$root\Wayfinder", "$root\Wayfinder\StrictCheck", "$root\Wayfinder\StrictCheck\LocalBaseline")
    $admins = @('S-1-5-18','S-1-5-32-544','S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464')
    $writeMask = [int][Security.AccessControl.RegistryRights]::SetValue -bor [int][Security.AccessControl.RegistryRights]::CreateSubKey -bor [int][Security.AccessControl.RegistryRights]::ChangePermissions -bor [int][Security.AccessControl.RegistryRights]::TakeOwnership -bor [int][Security.AccessControl.RegistryRights]::Delete
    $stamps = @()
    foreach ($path in $paths) {
        $acl = Get-Acl -LiteralPath $path -ErrorAction Stop
        $owner = $acl.GetOwner([Security.Principal.SecurityIdentifier]).Value
        if ($owner -notin $admins) { throw [UnauthorizedAccessException]::new('Local baseline ownership is not trusted.') }
        foreach ($ace in $acl.GetAccessRules($true,$true,[Security.Principal.SecurityIdentifier])) {
            if ($ace.AccessControlType -eq 'Allow' -and (([int]$ace.RegistryRights -band $writeMask) -ne 0) -and $ace.IdentityReference.Value -notin $admins -and -not ($ace.PropagationFlags -band [Security.AccessControl.PropagationFlags]::InheritOnly)) {
                throw [UnauthorizedAccessException]::new('Local baseline write permissions are not trusted.')
            }
        }
        $stamps += $acl.Sddl
    }
    $props = Get-ItemProperty -LiteralPath $paths[-1] -ErrorAction Stop
    return @{TargetId=$props.TargetId; ExpectedGateway=$props.ExpectedGateway; ExpectedDns=$props.ExpectedDns; TrustStamp=($stamps -join '|')
        IntakeIPv4=$props.IntakeIPv4; IntakePort=$props.IntakePort; IntakeClientThumbprint=$props.IntakeClientThumbprint}
}

# Read public enrollment only from the administrator's fixed mTLS channel.
# No request data, URL, redirect, credentials or DNS name comes from the file.
function Read-WfEnrollment($Baseline,[Threading.CancellationToken]$Token) {
    $addr = Convert-WfFixedPeer $Baseline.IntakeIPv4 'InterNetwork' $Baseline.IntakePort
    $thumb = $Baseline.IntakeClientThumbprint
    if ($thumb -isnot [string] -or $thumb -cnotmatch '\A[A-F0-9]{40}\z') {throw 'Invalid local intake certificate selector.'}
    $target = "https://$addr/v1/round"
    Write-Host "Read this device's enrolled round from $target with the configured machine certificate. No report will be sent."
    if ($Token.IsCancellationRequested -or (Read-Host 'Type YES to read the current enrollment') -cne 'YES') {throw 'Cancelled before network access.'}
    Add-Type -AssemblyName System.Net.Http
    $certificate = Get-Item -LiteralPath "Cert:\LocalMachine\My\$thumb" -ErrorAction Stop
    if (!$certificate.HasPrivateKey -or $certificate.Thumbprint -cne $thumb) {throw 'Local enrollment certificate unavailable.'}
    $handler = [Net.Http.HttpClientHandler]::new()
    $handler.AllowAutoRedirect=$false; $handler.UseProxy=$false; $handler.UseCookies=$false; $handler.UseDefaultCredentials=$false
    $handler.ClientCertificateOptions=[Net.Http.ClientCertificateOption]::Manual
    [void]$handler.ClientCertificates.Add($certificate)
    $client=[Net.Http.HttpClient]::new($handler)
    $client.Timeout=[TimeSpan]::FromSeconds(4)
    $client.MaxResponseContentBufferSize=4096
    $response=$null
    try {
        $response=$client.GetAsync($target,$Token).GetAwaiter().GetResult()
        if ([int]$response.StatusCode -ne 200) {throw 'No current enrolled round.'}
        $raw=$response.Content.ReadAsByteArrayAsync().GetAwaiter().GetResult()
        if (!$raw.Length -or $raw.Length -gt 4096) {throw 'Invalid enrollment length.'}
        return ConvertFrom-WfRoundJson ([Text.UTF8Encoding]::new($false,$true).GetString($raw))
    } finally {
        if ($response) {$response.Dispose()}
        $client.Dispose()
        $certificate.Dispose()
    }
}

function Get-WfEnrolledReader($Ticket,[scriptblock]$Reader,[scriptblock]$Enrollment,[Threading.CancellationToken]$Token) {
    $trusted=& $Reader
    if ($trusted -isnot [hashtable] -or [string]::IsNullOrWhiteSpace($trusted.TrustStamp) -or
        !$trusted.IntakeIPv4 -or !$trusted.IntakePort -or !$trusted.IntakeClientThumbprint) {throw 'No protected intake profile.'}
    $issued=& $Enrollment $trusted $Token
    if ($issued -isnot [hashtable] -or $issued.format -cne 'wayfinder-strict-round-v1' -or
        $issued.environment -cne 'field' -or $issued.runId -cne $Ticket.RunId -or $issued.targetId -cne $Ticket.TargetId -or
        $issued.startedAt -cne $Ticket.StartedAt -or $issued.deadline -cne $Ticket.Deadline -or $Token.IsCancellationRequested) {
        throw 'The local intake did not enroll this exact round.'
    }
    # Re-read the ACL and stable endpoint on each original baseline check.
    # A fixed pre-provisioned TargetId, if present, remains an extra constraint.
    $readTrusted=$Reader
    return {
        $current=& $readTrusted
        if ($current -isnot [hashtable] -or $current.TrustStamp -cne $trusted.TrustStamp -or
            $current.IntakeIPv4 -cne $trusted.IntakeIPv4 -or $current.IntakePort -ne $trusted.IntakePort -or
            $current.IntakeClientThumbprint -cne $trusted.IntakeClientThumbprint -or
            $current.ExpectedGateway -cne $trusted.ExpectedGateway -or ($current.ExpectedDns -join '|') -cne ($trusted.ExpectedDns -join '|') -or
            $current.TargetId -cne $trusted.TargetId -or ($current.TargetId -and $current.TargetId -cne $issued.targetId)) {return @{}}
        $bound=$current.Clone()
        $bound.TargetId=$issued.targetId
        return $bound
    }.GetNewClosure()
}

function Get-WfCheckedLocalBaseline([scriptblock]$Reader, [string]$Device) {
    try { $value = & $Reader }
    catch {
        if ($_.CategoryInfo.Category -in @('PermissionDenied','SecurityError') -or $_.Exception -is [UnauthorizedAccessException]) { return @{Error='access_denied'} }
        return @{}
    }
    if ($value -isnot [hashtable] -or $value.TargetId -isnot [string] -or $value.TargetId -cne $Device -or
        $value.ExpectedGateway -isnot [string] -or $value.TrustStamp -isnot [string] -or
        [string]::IsNullOrWhiteSpace($value.TrustStamp) -or $value.ExpectedDns -isnot [string[]] -or
        $value.ExpectedDns.Count -lt 1 -or $value.ExpectedDns.Count -gt 8) { return @{} }
    $gateway = Get-WfIp $value.ExpectedGateway
    if ($null -eq $gateway -or $gateway.AddressFamily -ne 'InterNetwork' -or $gateway.Equals([Net.IPAddress]::Any)) { return @{} }
    $dns = @()
    foreach ($address in $value.ExpectedDns) {
        $ip = Get-WfIp $address
        if ($null -eq $ip -or $ip.Equals([Net.IPAddress]::Any) -or $ip.Equals([Net.IPAddress]::IPv6Any)) { return @{} }
        $normal = $ip.ToString()
        if ($normal -cin $dns) { return @{} }
        $dns += $normal
    }
    return @{Gateway=$gateway.ToString(); Dns=[string[]]$dns; Stamp=$value.TrustStamp}
}

function Test-WfEchoIPv4([string]$Value) {
    $ip = Get-WfIp $Value
    if ($null -eq $ip -or $ip.AddressFamily -ne 'InterNetwork') { return $false }
    $b=$ip.GetAddressBytes()
    return -not ($b[0] -in @(0,10,127) -or $b[0] -ge 224 -or
      ($b[0] -eq 100 -and $b[1] -ge 64 -and $b[1] -le 127) -or ($b[0] -eq 169 -and $b[1] -eq 254) -or
      ($b[0] -eq 172 -and $b[1] -ge 16 -and $b[1] -le 31) -or
      ($b[0] -eq 192 -and ($b[1] -in @(0,168) -or ($b[1] -eq 88 -and $b[2] -eq 99))) -or
      ($b[0] -eq 198 -and ($b[1] -in @(18,19) -or ($b[1] -eq 51 -and $b[2] -eq 100))) -or ($b[0] -eq 203 -and $b[1] -eq 0 -and $b[2] -eq 113))
}
function Read-WfDnsHttps([string]$HostName,[string]$Label,[string]$Round,[hashtable]$Facts,[Threading.CancellationToken]$Token) {
    $labelHost = "$Label.$HostName."
    # DNS cmdlet runs in a disposable local pipeline with bounded wait. A unique
    # label avoids reusing a previous name; it does not prove the DoH transport.
    foreach ($t in @('A','AAAA')) {
        if ($Token.IsCancellationRequested) {return}
        $pipe=[PowerShell]::Create()
        try {
            $null=$pipe.AddCommand('Resolve-DnsName').AddParameter('Name',$labelHost).AddParameter('Type',$t).AddParameter('DnsOnly').AddParameter('NoHostsFile').AddParameter('QuickTimeout')
            $work=$pipe.BeginInvoke()
            if (-not $work.AsyncWaitHandle.WaitOne(1500)) { continue }
            $answer=@($pipe.EndInvoke($work) | Where-Object { $_.Type -eq $t -and ($_.Name.TrimEnd('.')) -ieq $labelHost.TrimEnd('.') } | Select-Object -First 32)
            if ($t -eq 'AAAA' -and $answer.Count -gt 0) { $Facts['terminal.dns.aaaa_observed']=$true }
            if ($t -eq 'A' -and $answer.Count -gt 0) {
                $fake=$false; $any=$false
                foreach($ans in $answer) {
                    $ip=Get-WfIp $ans.IPAddress
                    if($null -eq $ip -or $ip.AddressFamily -ne 'InterNetwork'){continue}
                    $any=$true;$oct=$ip.GetAddressBytes()
                    if($oct[0] -eq 198 -and $oct[1] -in @(18,19)){$fake=$true}
                    if(Test-WfEchoIPv4 $ans.IPAddress){$Facts['terminal.dns.a_ipv4']=$ans.IPAddress}
                }
                if($any){$Facts['terminal.dns.fakeip']=$fake}
            }
        } catch { } finally { $pipe.Stop();$pipe.Dispose() }
    }
    if ($Token.IsCancellationRequested) {return}
    Add-Type -AssemblyName System.Net.Http
    $handler=[Net.Http.HttpClientHandler]::new()
    $handler.AllowAutoRedirect=$false; $handler.UseProxy=$false
    $handler.UseCookies=$false;$handler.UseDefaultCredentials=$false
    $client=[Net.Http.HttpClient]::new($handler)
    $cancel=[Threading.CancellationTokenSource]::CreateLinkedTokenSource($Token,[Threading.CancellationToken]::None);$cancel.CancelAfter(3000)
    $message=$null;$response=$null;$stream=$null
    try {
        $message=[Net.Http.HttpRequestMessage]::new([Net.Http.HttpMethod]::Get,"https://$HostName/wayfinder/v1/exit-ip")
        $message.Version=[Version]'1.1';$message.Headers.Add('X-Wayfinder-Label',$Label);$message.Headers.Add('X-Wayfinder-Round',$Round)
        if ($Facts['controlled:binding']) { $message.Headers.Add('X-Wayfinder-Transaction',[string]$Facts['controlled:binding']) }
        $response=$client.SendAsync($message,[Net.Http.HttpCompletionOption]::ResponseHeadersRead,$cancel.Token).GetAwaiter().GetResult()
        if ([int]$response.StatusCode -ne 200) { return }
        $stream=$response.Content.ReadAsStreamAsync().GetAwaiter().GetResult()
        $buf=New-Object byte[] 65;$n=0
        while($n -lt 65){$m=$stream.ReadAsync($buf,$n,65-$n,$cancel.Token).GetAwaiter().GetResult();if($m -eq 0){break};$n+=$m}
        if($n -le 64){$ip=[Text.Encoding]::ASCII.GetString($buf,0,$n).Trim();if(Test-WfEchoIPv4 $ip){$Facts['terminal.egress.https_ipv4']=$ip}}
    } catch { } finally {
        $cancel.Cancel(); if($stream){$stream.Dispose()};if($response){$response.Dispose()};if($message){$message.Dispose()};$client.Dispose();$cancel.Dispose()
    }
}
function Convert-WfFixedPeer([object]$Text,[string]$Family,[object]$Port) {
    if ($Text -isnot [string] -or $Port -isnot [int] -or $Port -lt 1 -or $Port -gt 65535) {
        throw 'Malformed fixed endpoint.'
    }
    $a=Get-WfIp $Text
    if ($null -eq $a -or $a.AddressFamily.ToString() -ne $Family -or [Net.IPAddress]::IsLoopback($a)) {
        throw 'Malformed fixed endpoint address.'
    }
    $b=$a.GetAddressBytes()
    if (($Family -eq 'InterNetwork' -and ($b[0] -eq 0 -or $b[0] -ge 224 -or ($b[0] -eq 169 -and $b[1] -eq 254))) -or
        ($Family -eq 'InterNetworkV6' -and ($a.IsIPv4MappedToIPv6 -or (($b[0] -band 224) -ne 32) -or
        ($b[0] -eq 32 -and $b[1] -eq 1 -and $b[2] -eq 13 -and $b[3] -eq 184)))) {
        throw 'Fixed endpoint must be a unicast address of the selected family.'
    }
    return [Net.IPEndPoint]::new($a,$Port)
}
function New-WfStunRequest {
    [byte[]]$q=New-Object byte[] 20
    $q[1]=1; $q[4]=0x21; $q[5]=0x12; $q[6]=0xa4; $q[7]=0x42
    [byte[]]$nonce=New-Object byte[] 12
    $rng=[Security.Cryptography.RandomNumberGenerator]::Create()
    try { $rng.GetBytes($nonce) } finally { $rng.Dispose() }
    [Array]::Copy($nonce,0,$q,8,12)
    return ,$q
}
function Get-WfStunIPv4([Net.IPEndPoint]$Peer,[byte[]]$Query,[object]$Reply) {
    if ($null -eq $Reply -or $Reply.From -isnot [Net.IPEndPoint] -or !$Peer.Equals($Reply.From) -or $Reply.Data -isnot [byte[]]) { return }
    [byte[]]$d=$Reply.Data
    if ($d.Length -lt 20 -or $d.Length -gt 1024 -or ($d.Length % 4) -ne 0 -or $d[0] -ne 1 -or $d[1] -ne 1 -or (([int]$d[2] * 256 + $d[3]) -ne ($d.Length-20))) { return }
    for ($i=4;$i -lt 20;$i++) { if ($d[$i] -ne $Query[$i]) { return } }
    $seen=$null
    for ($i=20;$i -lt $d.Length;) {
        if ($i+4 -gt $d.Length) {return}
        $attr=[int]$d[$i]*256+$d[$i+1]
        $len=[int]$d[$i+2]*256+$d[$i+3]
        $off=$i+4
        $i=$off + (($len+3) -band 65532)
        if ($i -gt $d.Length) {return}
        if ($attr -eq 0x0020) {
            if ($null -ne $seen -or $len -ne 8 -or $d[$off] -ne 0 -or $d[$off+1] -ne 1 -or (([int]$d[$off+2]*256+$d[$off+3]) -bxor 0x2112) -eq 0) {return}
            $seen=[Net.IPAddress]::new([byte[]]@(($d[$off+4] -bxor 0x21),($d[$off+5] -bxor 0x12),($d[$off+6] -bxor 0xa4),($d[$off+7] -bxor 0x42))).ToString()
        } elseif ($attr -eq 0x8028) {
            if ($len -ne 4 -or $i -ne $d.Length) {return}
            [long]$crc=4294967295
            for ($n=0;$n -lt $off-4;$n++) {
                $crc=$crc -bxor $d[$n]
                for ($bit=0;$bit -lt 8;$bit++) {
                    if (($crc -band 1) -eq 1) {$crc=($crc -shr 1) -bxor 3988292384} else {$crc=$crc -shr 1}
                }
            }
            $crc=$crc -bxor 4294967295 -bxor 0x5354554e
            for ($n=0;$n -lt 4;$n++){if ((($crc -shr (24-8*$n)) -band 255) -ne $d[$off+$n]) {return}}
        } elseif ($attr -lt 0x8000 -or $attr -in @(0x8023,0x802b,0x802c)) { return }
    }
    if (Test-WfEchoIPv4 $seen) { return $seen }
}
function Wait-WfSocket([IAsyncResult]$Work,[Threading.CancellationToken]$Token,[Diagnostics.Stopwatch]$Clock) {
    while (!$Work.IsCompleted -and !$Token.IsCancellationRequested -and $Clock.ElapsedMilliseconds -lt 2000) {
        $null=$Work.AsyncWaitHandle.WaitOne(30)
    }
    return !$Token.IsCancellationRequested -and $Work.IsCompleted -and $Clock.ElapsedMilliseconds -lt 2000
}
function Read-WfStunSocket([Net.IPEndPoint]$Peer,[byte[]]$Query,[Threading.CancellationToken]$Token) {
    if ($Token.IsCancellationRequested) {return}
    $s=[Net.Sockets.Socket]::new([Net.Sockets.AddressFamily]::InterNetwork,[Net.Sockets.SocketType]::Dgram,[Net.Sockets.ProtocolType]::Udp)
    $clock=[Diagnostics.Stopwatch]::StartNew()
    try {
        $s.Connect($Peer)
        if ($Token.IsCancellationRequested -or $s.Send($Query) -ne $Query.Length) {return}
        [byte[]]$data=New-Object byte[] 1025
        $work=$s.BeginReceive($data,0,$data.Length,[Net.Sockets.SocketFlags]::None,$null,$null)
        if (!(Wait-WfSocket $work $Token $clock)) {return}
        $len=$s.EndReceive($work)
        if ($len -lt 20 -or $len -gt 1024 -or $Token.IsCancellationRequested) {return}
        # Connected UDP accepts datagrams from this peer only.
        return @{From=$s.RemoteEndPoint; Data=[byte[]]$data[0..($len-1)]}
    } catch {} finally { $s.Dispose() }
}
function Test-WfIPv6Socket([Net.IPEndPoint]$Peer,[Threading.CancellationToken]$Token) {
    if ($Token.IsCancellationRequested) {return 'unknown'}
    $s=[Net.Sockets.Socket]::new([Net.Sockets.AddressFamily]::InterNetworkV6,[Net.Sockets.SocketType]::Stream,[Net.Sockets.ProtocolType]::Tcp)
    $clock=[Diagnostics.Stopwatch]::StartNew()
    try {
        $s.DualMode=$false
        $work=$s.BeginConnect($Peer,$null,$null)
        if (!(Wait-WfSocket $work $Token $clock)) {return 'unknown'}
        $s.EndConnect($work)
        # A successful connection to the exact fixed IPv6 peer is observed
        # reachability, never proof of the device, approved egress or DoH.
        if (!$Token.IsCancellationRequested -and $s.Connected -and $Peer.Equals($s.RemoteEndPoint)) { return 'reachable' }
    } catch {
        $e=$_.Exception
        while ($e -and $e -isnot [Net.Sockets.SocketException]) {$e=$e.InnerException}
        if (!$Token.IsCancellationRequested -and $e -and $e.SocketErrorCode -eq [Net.Sockets.SocketError]::NetworkUnreachable) {return 'no_route'}
        # Timeout, permission errors and remote refusals do not prove blocking.
        # An explicit block may only be emitted by the trusted local observer.
    } finally {$s.Dispose()}
    return 'unknown'
}
function Read-WfControlled($Profile,[string]$Label,[string]$Round,[hashtable]$Facts,[scriptblock]$Consent,[scriptblock]$DnsHttps,[scriptblock]$Udp,[scriptblock]$IPv6,[Threading.CancellationToken]$Token) {
    Write-Host "Fixed endpoint: https://$($Profile.Host)/wayfinder/v1/exit-ip; DNS A/AAAA: $Label.$($Profile.Host)."
    if ($Profile.UDP) {Write-Host "Single STUN binding request: $($Profile.UDP)"}
    if ($Profile.IPv6) {Write-Host "Single IPv6 TCP reachability check: $($Profile.IPv6) (no application data)"}
    Write-Host 'Reveals your address. HTTPS sends the round ID, one-use label and STUN transaction ID if enabled. No files, credentials or system settings are sent. Ctrl+C cancels.'
    if ($Token.IsCancellationRequested -or (& $Consent) -cne 'YES') { throw 'Cancelled before network access.' }
    if ($Token.IsCancellationRequested) {throw 'Cancelled before network access.'}
    $work=@{'controlled:attempted'=$true}
    if ($Profile.UDP) {
        $q=New-WfStunRequest
        $work['controlled:binding']=[BitConverter]::ToString($q,8,12).Replace('-','').ToLowerInvariant()
    }
    $null=& $DnsHttps $Profile.Host $Label $Round $work $Token
    [void]$work.Remove('controlled:binding')
    if ($Profile.UDP -and !$Token.IsCancellationRequested) {
        $work['controlled:udp']=$true
        $reply=& $Udp $Profile.UDP $q $Token
        if (!$Token.IsCancellationRequested) {
            $ip=Get-WfStunIPv4 $Profile.UDP $q $reply
            if ($ip) {$work['terminal.egress.udp_ipv4']=$ip}
        }
    }
    if ($Profile.IPv6 -and !$Token.IsCancellationRequested) {
        $work['controlled:ipv6']='unknown'
        $v6=& $IPv6 $Profile.IPv6 $Token
        if (!$Token.IsCancellationRequested -and $v6 -in @('reachable','no_route','block_observed')) {$work['controlled:ipv6']=$v6}
    }
    if ($Token.IsCancellationRequested) {throw 'Cancelled before reporting.'}
    foreach($key in $work.Keys){$Facts[$key]=$work[$key]}
}
function Get-WfUtc {
    [DateTime]::UtcNow.ToString("yyyy-MM-dd'T'HH:mm:ss.fff'Z'", [Globalization.CultureInfo]::InvariantCulture)
}
function Read-WfRegistry([string]$Path, [string[]]$Names) {
    $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($Path, $false)
    if ($null -eq $key) { return $null }
    try {
        $out = @{}
        foreach ($name in $Names) { $out[$name] = $key.GetValue($name, $null, [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames) }
        return $out
    } finally { $key.Dispose() }
}
function Record-WfReadError([hashtable]$Result, [string[]]$Keys, [Management.Automation.ErrorRecord]$Failure) {
    $denied = $Failure.Exception -is [UnauthorizedAccessException] -or $Failure.Exception -is [Security.SecurityException] -or
        $Failure.CategoryInfo.Category -eq [Management.Automation.ErrorCategory]::PermissionDenied -or
        $Failure.FullyQualifiedErrorId -match 'AccessDenied|PermissionDenied|UnauthorizedAccess|WBEM_E_ACCESS_DENIED'
    foreach ($id in $Keys) {
        if ($denied) { $Result[('error:'+$id)] = 'access_denied' }
    }
}
function Get-WfLocalReportPath([string]$InputPath) {
    if ($InputPath -match '^[\\/]{2}') { throw 'Choose a local report path, not a network or device path.' }
    $local = [IO.Path]::GetFullPath($InputPath)
    if ($local -notmatch '^[A-Za-z]:\\[^:]+$' -or ([IO.DriveInfo]::new([IO.Path]::GetPathRoot($local))).DriveType -ne [IO.DriveType]::Fixed) {
        throw 'Choose a report path on a local fixed drive.'
    }
    # A redirected parent could write outside the chosen local directory.
    for ($parent = [IO.Path]::GetDirectoryName($local); $parent; $parent = [IO.Path]::GetDirectoryName($parent)) {
        $attr = [IO.File]::GetAttributes($parent)
        if (($attr -band [IO.FileAttributes]::ReparsePoint) -ne 0) { throw 'Choose a report folder that is not redirected.' }
    }
    return $local
}
# A round handoff is a bounded correlation input, never an authorization
# receipt or a switch for selecting the controlled collector.
function Get-WfRoundClock {
    [DateTime]::UtcNow.ToString("yyyy-MM-dd'T'HH:mm:ss.fffffff'Z'", [Globalization.CultureInfo]::InvariantCulture)
}
function Get-WfRoundInstant([string]$Value) {
    $m = [regex]::Match($Value, '\A([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2})(?:\.([0-9]{1,9}))?Z\z')
    if (-not $m.Success) { throw 'Round time must be an exact UTC Z timestamp.' }
    $culture = [Globalization.CultureInfo]::InvariantCulture
    $second = [datetime]::ParseExact($m.Groups[1].Value, "yyyy-MM-dd'T'HH:mm:ss", $culture)
    $fraction = [decimal]::Parse($m.Groups[2].Value.PadRight(9,'0'), $culture)
    $instant = [decimal]$second.Ticks * 100 + $fraction
    if ($instant -eq 0) { throw 'Round time cannot be the empty calendar instant.' }
    return $instant
}
function Get-WfRoundLocalPath([string]$InputPath) {
    if ([string]::IsNullOrWhiteSpace($InputPath) -or $InputPath -match '^[\\/]{2}|^[A-Za-z]:[^\\/]') {
        throw 'Choose a local fixed-drive round file.'
    }
    $parts = ($InputPath -split '[\\/]')
    foreach ($part in $parts) {
        if ($part -in @('', '.', '..') -or $part -match '^[A-Za-z]:$') { continue }
        if ($part -match '[:<>|"?*\x00-\x1f]|[ .]\z|^(?:con|prn|aux|nul|conin\$|conout\$|com[1-9\u00b9\u00b2\u00b3]|lpt[1-9\u00b9\u00b2\u00b3])(?:\s*\.|\z)') {
            throw 'The round path must not contain a device, alias or stream name.'
        }
    }
    $local = Get-WfLocalReportPath $InputPath
    $attr = [IO.File]::GetAttributes($local)
    if (($attr -band ([IO.FileAttributes]::Directory -bor [IO.FileAttributes]::Device -bor [IO.FileAttributes]::ReparsePoint)) -ne 0) {
        throw 'Choose one unredirected, regular round file.'
    }
    return $local
}
function Confirm-WfRoundOpenedPath([IO.FileStream]$File, [string]$Local) {
    # Verify the opened handle before reading any bytes; the earlier path
    # check alone cannot establish what a changed parent resolves to.
    if (-not ('WayfinderRoundNative' -as [type])) {
        Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
using System.Text;
using Microsoft.Win32.SafeHandles;
public static class WayfinderRoundNative {
    [DllImport("kernel32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
    public static extern uint GetFinalPathNameByHandle(SafeFileHandle handle, StringBuilder name, uint length, uint flags);
}
'@
    }
    $buffer = [Text.StringBuilder]::new(32768)
    $n = [WayfinderRoundNative]::GetFinalPathNameByHandle($File.SafeFileHandle, $buffer, $buffer.Capacity, 0)
    if ($n -eq 0 -or $n -ge $buffer.Capacity -or
        -not [string]::Equals($buffer.ToString(), ('\\?\' + $Local), [StringComparison]::OrdinalIgnoreCase)) {
        throw 'The opened round file did not resolve to the selected local path.'
    }
    if ((Get-WfRoundLocalPath $Local) -cne $Local) { throw 'The round path changed while opening.' }
}
function ConvertFrom-WfRoundString([string]$Token) {
    # This runs only over strings already validated by the JSON tokenizer.
    # Decode escapes before key matching so "\u0072unId" and "runId" collide.
    $inner = $Token.Substring(1, $Token.Length - 2)
    return [regex]::Replace($inner, '\\(?:u([A-Fa-f0-9]{4})|(["\\/bfnrt]))', {
        param($match)
        if ($match.Groups[1].Success) { return [string][char][Convert]::ToInt32($match.Groups[1].Value, 16) }
        switch -CaseSensitive ($match.Groups[2].Value) {
            'b' { return [string][char]8 }
            'f' { return [string][char]12 }
            'n' { return [string][char]10 }
            'r' { return [string][char]13 }
            't' { return [string][char]9 }
            default { return $match.Groups[2].Value }
        }
    })
}
function ConvertFrom-WfRoundJson([string]$Json) {
    # The exact ticket schema needs only a flat object with JSON string
    # keys and values. No relaxed/case-folding ConvertFrom-Json behavior.
    $stringToken = '"(?:[^"\\\x00-\x1f]|\\(?:["\\/bfnrt]|u[A-Fa-f0-9]{4}))*"'
    $head = [regex]::Match($Json, '\A[ \t\r\n]*\{')
    if (-not $head.Success) { throw 'The round ticket must be a six-field JSON object.' }
    $pair = [regex]::new('\G[ \t\r\n]*(?<k>' + $stringToken + ')[ \t\r\n]*:[ \t\r\n]*(?<v>' + $stringToken + ')[ \t\r\n]*(?<sep>,|\})')
    $values = @{}
    $pos = $head.Length
    for ($i = 0; $i -lt 6; $i++) {
        $value = $pair.Match($Json, $pos)
        if (-not $value.Success) { throw 'Round ticket entries must use JSON strings and valid separators.' }
        $key = ConvertFrom-WfRoundString $value.Groups['k'].Value
        if ($key -cnotin @('format','runId','targetId','startedAt','deadline','environment') -or $values.ContainsKey($key)) {
            throw 'The round ticket has an unknown or duplicate field.'
        }
        $values[$key] = ConvertFrom-WfRoundString $value.Groups['v'].Value
        $pos += $value.Length
        if ($value.Groups['sep'].Value -eq '}') {
            if ($i -ne 5 -or $Json.Substring($pos) -cnotmatch '\A[ \t\r\n]*\z') {
                throw 'The round ticket must have exactly six fields and no trailing data.'
            }
            return $values
        }
    }
    throw 'The round ticket must end after exactly six fields.'
}
function Read-WfRoundFile([string]$InputPath) {
    $local = Get-WfRoundLocalPath $InputPath
    [byte[]]$bytes = New-Object byte[] 4097
    $file = [IO.File]::Open($local, [IO.FileMode]::Open, [IO.FileAccess]::Read, [IO.FileShare]::Read)
    try {
        Confirm-WfRoundOpenedPath $file $local
        if ($file.Length -gt 4096) { throw 'The round ticket exceeds 4096 bytes.' }
        $n = 0
        while ($n -lt $bytes.Length) {
            $count = $file.Read($bytes, $n, $bytes.Length - $n)
            if ($count -eq 0) { break }
            $n += $count
        }
    } finally { $file.Dispose() }
    if ($n -gt 4096) { throw 'The round ticket exceeds 4096 bytes.' }
    $skip = 0
    if ($n -ge 3 -and $bytes[0] -eq 239 -and $bytes[1] -eq 187 -and $bytes[2] -eq 191) { $skip = 3 }
    $json = [Text.UTF8Encoding]::new($false, $true).GetString($bytes, $skip, $n - $skip)
    $r = ConvertFrom-WfRoundJson $json
    if ($r.format -cne 'wayfinder-strict-round-v1' -or $r.runId -cnotmatch '\A[A-Za-z0-9_-]{32}\z' -or
        $r.targetId -cnotmatch '\A[a-f0-9]{32}\z' -or $r.environment -cnotin @('field','synthetic')) {
        throw 'Round ticket format, identifiers or environment are invalid.'
    }
    $begin = Get-WfRoundInstant $r.startedAt
    $deadline = Get-WfRoundInstant $r.deadline
    if ($deadline -le $begin -or ($deadline - $begin) -gt 120000000000) {
        throw 'The round ticket deadline must follow its start by at most 120 seconds.'
    }
    return @{ RunId = $r.runId; TargetId = $r.targetId; StartedAt = $r.startedAt; Environment = $r.environment
              BeginInstant = $begin; DeadlineInstant = $deadline; Deadline = $r.deadline }
}
function Confirm-WfRoundWindow($Round, [decimal]$Now) {
    if ($Now -lt $Round.BeginInstant -or $Now -ge $Round.DeadlineInstant) {
        throw 'The round ticket is outside its original time window.'
    }
}

function Find-WfProcess([string[]]$Names) {
    $errs = @()
    $found = @(Get-Process -Name $Names -ErrorAction SilentlyContinue -ErrorVariable errs)
    foreach ($problem in $errs) {
        if ($problem.FullyQualifiedErrorId -notlike 'NoProcessFoundForGivenName,*') { return $null }
    }
    return ($found.Count -gt 0)
}
function Classify-WfWinHttp([string]$Summary) {
    if ($Summary -match '(?im)^\s*(?:Proxy Server\(s\)|代理服务器)\s*[:：]\s*\S+') { return $true }
    if ($Summary -match '(?im)^\s*(?:Direct access \(no proxy server\)|直接访问\s*[（(]没有代理服务器[）)])\.?\s*$') { return $false }
    return $null
}
function Get-WfIp([string]$Text) {
    $addr = $null
    if (-not $Text -or -not [Net.IPAddress]::TryParse($Text, [ref]$addr)) { return $null }
    if ($Text.Contains('%') -or $Text -ne $addr.ToString()) { return $null }
    return $addr
}
function Compare-WfDns([string[]]$Seen, [string[]]$Expected) {
    if ($Expected.Count -eq 0 -or $Seen.Count -eq 0) { return $null }
    $actualSet = @()
    foreach ($raw in $Seen) {
        $ip = Get-WfIp $raw
        if ($null -eq $ip) { return $null }
        $actualSet += $ip.ToString()
    }
    $a = @($actualSet | Sort-Object -Unique); $b = @($Expected | Sort-Object -Unique)
    if ($a.Count -ne $b.Count) { return $false }
    for ($i = 0; $i -lt $a.Count; $i++) { if ($a[$i] -cne $b[$i]) { return $false } }
    return $true
}
function Get-WfDefaultV4([object[]]$Routes, [object[]]$Interfaces) {
    $eligible = @()
    foreach ($r in $Routes) {
        if ($r.DestinationPrefix -notin @('0.0.0.0/0','0.0.0.0/1','128.0.0.0/1')) { continue }
        # A split default changes the actual default path even when an ordinary
        # /0 still exists. Never certify that /0 from a split-default snapshot.
        if ($r.State -in @('Dead','Invalid','Unreachable')) { continue }
        $ifs = @($Interfaces | Where-Object InterfaceIndex -eq $r.InterfaceIndex)
        if ($ifs.Count -eq 1 -and $ifs[0].ConnectionState -eq 'Disconnected') { continue }
        if ($r.State -ne 'Alive' -or $ifs.Count -ne 1 -or $ifs[0].ConnectionState -ne 'Connected' -or
            $null -eq $r.RouteMetric -or $null -eq $ifs[0].InterfaceMetric) { return $null }
        if ($r.DestinationPrefix -ne '0.0.0.0/0') { return $null }
        $addr = Get-WfIp ([string]$r.NextHop)
        if ($null -eq $addr -or $addr.AddressFamily -ne 'InterNetwork') { return $null }
        # On-link defaults rank normally. If they win, there is no distinct
        # gateway to compare, rather than a reason to accept a secondary route.
        $eligible += [pscustomobject]@{ NextHop = $addr.ToString(); InterfaceIndex = [int]$r.InterfaceIndex
            Metric = [long]$r.RouteMetric + [long]$ifs[0].InterfaceMetric }
    }
    $ordered = @($eligible | Sort-Object Metric, InterfaceIndex, NextHop)
    if ($ordered.Count -eq 0) { return $null }
    $best = $ordered[0]
    foreach ($other in $ordered) {
        if ($other.Metric -ne $best.Metric) { break }
        if ($other.InterfaceIndex -ne $best.InterfaceIndex -or $other.NextHop -cne $best.NextHop) { return $null }
    }
    if ($best.NextHop -eq '0.0.0.0') { return $null }
    return $best
}
function Get-WfAdapterInfo([object[]]$Adapters, [string]$Kind, $DefaultRoute) {
    $pattern = switch ($Kind) {
        'wintun' { '(?i)(?<![a-z])wintun(?![a-z])' }
        'meta_tun' { '(?i)(?<![a-z])(?:meta[ -]?tun|mihomo[ -]?tun)(?![a-z])' }
        default { throw 'Unknown adapter category.' }
    }
    $matching = @($Adapters | Where-Object { $_.InterfaceDescription -match $pattern -or $_.Name -match $pattern })
    $known = @($matching | Where-Object { $null -ne $_.AdminStatus -and ([string]$_.AdminStatus -in @('Up','Down','Testing','1','2','3')) })
    $enabled = @($matching | Where-Object { [string]$_.AdminStatus -in @('Up','1') })
    $enableValue = $null
    if ($enabled.Count -gt 0) { $enableValue = $true }
    elseif ($known.Count -eq $matching.Count) { $enableValue = $false }
    $used = $null
    # In use means selected IPv4 default, not an assessment of every path.
    if ($null -ne $DefaultRoute) {
        $used = (@($matching | Where-Object InterfaceIndex -eq $DefaultRoute.InterfaceIndex).Count -gt 0)
    }
    return @{ installed = ($matching.Count -gt 0); enabled = $enableValue; in_use = $used }
}
function Read-WfConfiguration([string]$Gateway, [string[]]$Dns) {
    $ret = @{}
    try {
        $internet = Read-WfRegistry 'Software\Microsoft\Windows\CurrentVersion\Internet Settings' @('ProxyEnable','AutoConfigURL')
        if ($null -ne $internet) {
            if ($internet.ProxyEnable -is [int] -and $internet.ProxyEnable -in @(0,1)) {
                $ret['terminal.proxy.system_enabled'] = ($internet.ProxyEnable -eq 1)
            }
            # An absent or unreadable registry value is not an observed disabled PAC.
            if ($internet.AutoConfigURL -is [string]) {
                $ret['terminal.proxy.pac_configured'] = -not [string]::IsNullOrWhiteSpace($internet.AutoConfigURL)
            }
        }
    } catch { Record-WfReadError $ret @('terminal.proxy.system_enabled','terminal.proxy.pac_configured') $_ }
    try {
        $exe = Join-Path $env:SystemRoot 'System32\netsh.exe'
        $summary = & $exe winhttp show proxy 2>$null
        if ($LASTEXITCODE -eq 0) { $ret['terminal.proxy.winhttp_configured'] = Classify-WfWinHttp ($summary -join [Environment]::NewLine) }
    } catch { }
    try { $ret['terminal.proxy.clash_running'] = Find-WfProcess @('clash','clash-meta','clash-verge','clash-verge-service') } catch { }
    try { $ret['terminal.proxy.mihomo_running'] = Find-WfProcess @('mihomo') } catch { }
    $default = $null
    try {
        $routes = @(Get-NetRoute -AddressFamily IPv4 -PolicyStore ActiveStore -ErrorAction Stop)
        $ifs = @(Get-NetIPInterface -AddressFamily IPv4 -PolicyStore ActiveStore -ErrorAction Stop)
        $default = Get-WfDefaultV4 $routes $ifs
        if ($null -ne $default -and $Gateway) { $ret['terminal.network.gateway_matches'] = ($default.NextHop -ceq $Gateway) }
    } catch { Record-WfReadError $ret @('terminal.network.gateway_matches','terminal.network.dns_matches') $_ }
    try {
        if ($null -ne $default -and $Dns.Count -gt 0) {
            $rows = @(Get-DnsClientServerAddress -InterfaceIndex $default.InterfaceIndex -ErrorAction Stop)
            $ret['terminal.network.dns_matches'] = Compare-WfDns @($rows | ForEach-Object { $_.ServerAddresses }) $Dns
        }
    } catch { Record-WfReadError $ret @('terminal.network.dns_matches') $_ }
    try {
        $adapters = @(Get-NetAdapter -IncludeHidden -ErrorAction Stop)
        foreach ($kind in @('wintun','meta_tun')) {
            $coverage = Get-WfAdapterInfo $adapters $kind $default
            foreach ($state in @('installed','enabled','in_use')) { $ret[('terminal.proxy.{0}_{1}' -f $kind,$state)] = $coverage[$state] }
        }
    } catch { }
    try {
        $rows = @(Get-NetIPAddress -AddressFamily IPv6 -PolicyStore ActiveStore -ErrorAction Stop)
        $ret['terminal.network.ipv6_address_present'] = @($rows | Where-Object {
            $_.IPAddress -notin @('::','::1') -and $_.AddressState -in @('Preferred','Deprecated')
        }).Count -gt 0
    } catch { }
    try {
        $rows = @(Get-NetRoute -AddressFamily IPv6 -PolicyStore ActiveStore -ErrorAction Stop)
        $ifs = @(Get-NetIPInterface -AddressFamily IPv6 -PolicyStore ActiveStore -ErrorAction Stop)
        $connected = @($ifs | Where-Object ConnectionState -eq 'Connected' | ForEach-Object InterfaceIndex)
        $ret['terminal.network.ipv6_default_route_present'] = @($rows | Where-Object {
            $_.DestinationPrefix -eq '::/0' -and $_.State -eq 'Alive' -and $_.InterfaceIndex -in $connected
        }).Count -gt 0
    } catch { }
    try {
        # Current user preference only; never invoke a location provider.
        $loc = Read-WfRegistry 'Software\Microsoft\Windows\CurrentVersion\CapabilityAccessManager\ConsentStore\location' @('Value')
        if ($null -ne $loc -and $loc.Value -in @('Allow','Deny')) { $ret['terminal.system.location_enabled'] = ($loc.Value -eq 'Allow') }
    } catch { }
    try {
        $z = [TimeZoneInfo]::Local
        $ret['terminal.system.timezone'] = $z.Id
        $ret['terminal.system.utc_offset_minutes'] = [int]$z.GetUtcOffset([DateTime]::UtcNow).TotalMinutes
    } catch { }
    try { $ret['terminal.system.region'] = ([Globalization.RegionInfo]::new((Get-Culture -ErrorAction Stop).Name)).TwoLetterISORegionName } catch { }
    try { $ret['terminal.system.language'] = (Get-UICulture -ErrorAction Stop).Name } catch { }
    try {
        $exe = Join-Path $env:SystemRoot 'System32\w32tm.exe'
        # Query only; never resync, query a remote peer, or return its name.
        $source = (& $exe /query /source 2>$null) -join [Environment]::NewLine
        if ($LASTEXITCODE -eq 0) {
            if ($source -match '(?i)Local CMOS Clock|Free-running System Clock|本地\s*CMOS\s*时钟|自由运行') {
                $ret['terminal.system.clock_reference'] = 'system_clock'
            } elseif (-not [string]::IsNullOrWhiteSpace($source)) {
                $ret['terminal.system.clock_reference'] = 'windows_time'
            }
        }
    } catch { }
    return $ret
}
function New-WfStrictReport([string]$Id, [string]$Device, [string]$Started, [string]$Sampled, [string]$Finished, [string]$Kind, [hashtable]$Values) {
    $boolIds = @(
        'terminal.proxy.system_enabled','terminal.proxy.pac_configured','terminal.proxy.winhttp_configured',
        'terminal.proxy.clash_running','terminal.proxy.mihomo_running',
        'terminal.proxy.wintun_installed','terminal.proxy.wintun_enabled','terminal.proxy.wintun_in_use',
        'terminal.proxy.meta_tun_installed','terminal.proxy.meta_tun_enabled','terminal.proxy.meta_tun_in_use',
        'terminal.network.gateway_matches','terminal.network.dns_matches','terminal.network.ipv6_address_present','terminal.network.ipv6_default_route_present',
        'terminal.system.location_enabled'
    )
    $passive = $boolIds + @('terminal.system.timezone','terminal.system.region','terminal.system.language',
        'terminal.system.clock_reference','terminal.system.utc_offset_minutes')
    $notIncluded = @('terminal.network.ipv6_reachable','terminal.egress.https_ipv4','terminal.egress.udp_ipv4','terminal.dns.a_ipv4',
        'terminal.dns.fakeip','terminal.system.clock_offset_ms','terminal.system.clock_uncertainty_ms')
    if ($Values['controlled:attempted']) { $notIncluded += 'terminal.dns.aaaa_observed' }
    switch ($Values['controlled:ipv6']) {
        'no_route' {$notIncluded += 'terminal.network.ipv6_no_route'}
        'block_observed' {$notIncluded += 'terminal.network.ipv6_block_observed'}
    }
    $lines = foreach ($key in ($passive + $notIncluded)) {
        $entry = [ordered]@{ id = $key; source = 'configuration'; status = 'unknown'; observedAt = $Sampled; reason = 'unsupported' }
        if ($key -in $notIncluded) {
            $entry.source = 'terminal_measured'; $entry.status = 'not_tested'; $entry.reason = 'not_run'
            if ($key -eq 'terminal.egress.udp_ipv4' -and $Values['controlled:udp']) {
                $entry.status='unknown';$entry.reason='uncorrelated'
                $v=$Values[$key]
                if ($v -is [string] -and (Test-WfEchoIPv4 $v)) { $entry.status='observed';$entry.reason='probe_observed';$entry.observed=$v }
            }
            if ($key -eq 'terminal.network.ipv6_reachable' -and $Values['controlled:ipv6']) {
                $entry.status='unknown';$entry.reason='uncorrelated'
                if ($Values['controlled:ipv6'] -in @('reachable','no_route','block_observed')) {
                    $entry.status='observed';$entry.reason='probe_observed';$entry.observed=($Values['controlled:ipv6'] -eq 'reachable')
                }
            }
            if ($key -in @('terminal.network.ipv6_no_route','terminal.network.ipv6_block_observed')) {
                $entry.status='observed';$entry.reason='probe_observed';$entry.observed=$true
                if($key -eq 'terminal.network.ipv6_block_observed'){$entry.reason='blocking_observed'}
            }
            if($Values['controlled:attempted'] -and $key -in @('terminal.dns.fakeip','terminal.dns.a_ipv4','terminal.dns.aaaa_observed','terminal.egress.https_ipv4')) {
                $entry.status='unknown';$entry.reason='uncorrelated';$v=$Values[$key]
                if(($key -in @('terminal.dns.fakeip','terminal.dns.aaaa_observed') -and $v -is [bool]) -or ($v -is [string] -and (Test-WfEchoIPv4 $v))) {$entry.status='observed';$entry.reason='probe_observed';$entry.observed=$v}
            }
        } else {
            if ($Values[('error:'+$key)] -eq 'access_denied') { $entry.reason = 'access_denied' }
            $value = $Values[$key]
            $valid = switch ($key) {
                'terminal.system.timezone' {
                    $value -is [string] -and $value -cmatch '\A[A-Za-z][A-Za-z0-9_+ ./-]{0,95}\z' -and
                        $value -cnotmatch '\.\.|//|/[^/]*/[^/]*/'
                }
                'terminal.system.region' { $value -is [string] -and $value -cmatch '^[A-Z]{2}$' }
                'terminal.system.language' { $value -is [string] -and $value -cmatch '^[A-Za-z]{2,8}(?:-[A-Za-z0-9]{1,8}){0,5}$' }
                'terminal.system.clock_reference' { $value -is [string] -and $value -cin @('system_clock','windows_time','local_fallback','ntp_unspecified') }
                'terminal.system.utc_offset_minutes' { $value -is [int] -and $value -ge -840 -and $value -le 840 }
                default { $value -is [bool] }
            }
            if ($valid -and $entry.reason -cne 'access_denied') {
                $entry.status = 'observed'; $entry.reason = 'value_read'; $entry.observed = $value
            }
        }
        [pscustomobject]$entry
    }
    return [pscustomobject][ordered]@{
        format = 'wayfinder-strict-check'; version = 1; runId = $Id; targetId = $Device
        startedAt = $Started; completedAt = $Finished; environment = $Kind; observations = @($lines)
    }
}

# The CLI and the offline harness share this complete execution and output
# path. Transport hooks are functions only, never script command-line inputs.
function Invoke-WfCheck {
    param(
        [string]$RunId,[string]$TargetId,[string]$ExpectedGateway,[string[]]$ExpectedDns=@(),
        [string]$ReportPath,[switch]$SyntheticExample,[switch]$ControlledRound,
        [scriptblock]$ProfileReader={Get-WfControlledProfile},
        [scriptblock]$Consent={Read-Host 'Type YES to probe only these fixed endpoints'},
        [scriptblock]$ConfigurationReader={param($gateway,$dns) Read-WfConfiguration $gateway $dns},
        [scriptblock]$DnsHttps=${function:Read-WfDnsHttps},
        [scriptblock]$UDP=${function:Read-WfStunSocket},
        [scriptblock]$IPv6=${function:Test-WfIPv6Socket},
        [Threading.CancellationToken]$Token=[Threading.CancellationToken]::None,
        [string]$RoundFile,
        [switch]$UseLocalBaseline,
        [switch]$UseLiveIntake,
        [scriptblock]$EnrollmentReader=${function:Read-WfEnrollment},
        [switch]$OfflineReport,
        [scriptblock]$LocalBaselineReader={Get-WfLocalBaseline},
        [scriptblock]$Clock={Get-WfRoundClock}
    )
    # Offline reports are local observations only, never a protected-round handoff.
    # Check every explicitly supplied conflicting parameter, including empty values
    # and false switches, before a clock, file, baseline or collector is read.
    if ($OfflineReport) {
        if ([string]::IsNullOrWhiteSpace($ReportPath)) { throw 'OfflineReport requires a nonempty ReportPath.' }
        foreach ($name in @('RunId','TargetId','RoundFile','ExpectedGateway','ExpectedDns','UseLocalBaseline','UseLiveIntake','ControlledRound')) {
            if ($PSBoundParameters.ContainsKey($name)) { throw 'OfflineReport cannot be mixed with round, baseline or controlled parameters.' }
        }
        $RunId = [guid]::NewGuid().ToString('N')
        $TargetId = [guid]::NewGuid().ToString('N')
    }
    $round = $null
    if ($PSBoundParameters.ContainsKey('RoundFile')) {
        if ($PSBoundParameters.ContainsKey('RunId') -or $PSBoundParameters.ContainsKey('TargetId') -or
            $PSBoundParameters.ContainsKey('ExpectedGateway') -or $PSBoundParameters.ContainsKey('ExpectedDns')) {
            throw 'RoundFile cannot be mixed with legacy round parameters.'
        }
        $round = Read-WfRoundFile $RoundFile
        if ($round.Environment -ceq 'synthetic' -and -not $SyntheticExample) {
            throw 'Synthetic handoffs require explicit SyntheticExample mode.'
        }
        $RunId = $round.RunId
        $TargetId = $round.TargetId
        if ($ControlledRound -and ($SyntheticExample -or $round.Environment -cne 'field' -or !$UseLocalBaseline -or !$UseLiveIntake)) {
            throw 'Active handoff collection requires a field ticket, explicit consent, live registration and the protected local baseline.'
        }
    }
    if ($UseLiveIntake -and (!$UseLocalBaseline -or !$ControlledRound -or $SyntheticExample -or !$round -or $round.Environment -cne 'field')) {
        throw 'Live intake requires a non-synthetic controlled handoff and the protected baseline.'
    }
    if ($UseLocalBaseline -and ($null -eq $round -or $SyntheticExample -or $round.Environment -cne 'field')) {
        throw 'Local baseline comparison requires a non-synthetic field RoundFile.'
    }
    if ($RunId -cnotmatch '^[A-Za-z0-9_-]{32}$' -or $TargetId -cnotmatch '^[a-f0-9]{32}$') {
        throw 'Enter the run ID and the lowercase opaque target ID shown by Wayfinder.'
    }
    $gatewayAddress = ''
    if ($ExpectedGateway) {
        $g = Get-WfIp $ExpectedGateway
        if ($null -eq $g -or $g.AddressFamily -ne 'InterNetwork' -or $g.Equals([Net.IPAddress]::Any)) {
            throw 'Expected gateway must be one canonical IPv4 address.'
        }
        $gatewayAddress = $g.ToString()
    }
    if ($ExpectedDns.Count -gt 8) { throw 'Expected DNS supports at most eight addresses.' }
    $normalDns = @()
    foreach ($d in $ExpectedDns) {
        $ip = Get-WfIp $d
        if ($null -eq $ip -or $ip.Equals([Net.IPAddress]::Any) -or $ip.Equals([Net.IPAddress]::IPv6Any)) {
            throw 'Expected DNS must contain only canonical IP addresses.'
        }
        $normalDns += $ip.ToString()
    }
    if ($round) {
        $started = $round.StartedAt
        $startUtc = Get-WfRoundInstant (& $Clock)
        Confirm-WfRoundWindow $round $startUtc
    } else {
        $started = Get-WfUtc
        $startUtc = [DateTimeOffset]::Parse($started, [Globalization.CultureInfo]::InvariantCulture)
    }
    $timer = [Diagnostics.Stopwatch]::StartNew()
    if ($SyntheticExample -and $ControlledRound) { throw 'Synthetic mode never starts a controlled round.' }
    if ($SyntheticExample) {
        $kind = 'synthetic'
        $facts = @{
            'terminal.proxy.system_enabled' = $false; 'terminal.proxy.pac_configured' = $true
            'terminal.proxy.wintun_installed' = $true; 'terminal.proxy.wintun_enabled' = $false
            'terminal.network.gateway_matches' = $false
            'terminal.system.timezone' = 'UTC'; 'terminal.system.utc_offset_minutes' = 0
            'terminal.system.region' = 'ZZ'; 'terminal.system.language' = 'und'
        }
        # The existing function-only reader hook can supply a pure synthetic
        # fixture for offline tests. The script CLI cannot bind this hook.
        if ($OfflineReport -and $PSBoundParameters.ContainsKey('ConfigurationReader')) {
            $facts = & $ConfigurationReader $gatewayAddress $normalDns
        }
    } else {
        $kind = 'field'
        $prior = @{}
        if ($UseLocalBaseline) {
            if ($Token.IsCancellationRequested) {throw 'Cancelled before passive collection.'}
            if ($UseLiveIntake) {
                $LocalBaselineReader=Get-WfEnrolledReader $round $LocalBaselineReader $EnrollmentReader $Token
                Confirm-WfRoundWindow $round (Get-WfRoundInstant (& $Clock))
            }
            $prior = Get-WfCheckedLocalBaseline $LocalBaselineReader $TargetId
            if ($Token.IsCancellationRequested) {throw 'Cancelled before passive collection.'}
            $beforeRead = Get-WfRoundInstant (& $Clock)
            Confirm-WfRoundWindow $round $beforeRead
            if ($beforeRead -lt $startUtc) {throw 'Collection time cannot be correlated; rerun the check.'}
            if ($prior.Gateway) { $gatewayAddress = $prior.Gateway; $normalDns = $prior.Dns }
        }
        $facts = & $ConfigurationReader $gatewayAddress $normalDns
        if ($UseLocalBaseline) {
            if ($Token.IsCancellationRequested) {throw 'Cancelled before reporting.'}
            $afterRead = Get-WfRoundInstant (& $Clock)
            Confirm-WfRoundWindow $round $afterRead
            if ($afterRead -lt $beforeRead) {throw 'Collection time cannot be correlated; rerun the check.'}
            $later = Get-WfCheckedLocalBaseline $LocalBaselineReader $TargetId
            if (-not $prior.Gateway -or -not $later.Gateway -or $later.Gateway -cne $prior.Gateway -or
                ($later.Dns -join '|') -cne ($prior.Dns -join '|') -or $later.Stamp -cne $prior.Stamp) {
                foreach ($key in @('terminal.network.gateway_matches','terminal.network.dns_matches')) {
                    [void]$facts.Remove($key)
                    [void]$facts.Remove('error:'+$key)
                    if ($prior.Error -eq 'access_denied' -or $later.Error -eq 'access_denied') { $facts['error:'+$key] = 'access_denied' }
                }
            }
        }
        if ($ControlledRound) {
            $profile=& $ProfileReader
            $label=[Guid]::NewGuid().ToString('N')
            if ($round) {
                if (!$prior.Gateway -or !$later.Gateway -or !$facts.ContainsKey('terminal.network.gateway_matches') -or
                    !$facts.ContainsKey('terminal.network.dns_matches') -or $facts['terminal.network.gateway_matches'] -ne $true -or
                    $facts['terminal.network.dns_matches'] -ne $true -or !$profile.UDP) {
                    throw 'Active collection needs a verified local gateway, DNS and administrator-configured UDP peer.'
                }
                # Never accept a target or URL from a handoff. Check the original
                # deadline again after consent and cancel in-flight collection.
                $active = [Threading.CancellationTokenSource]::CreateLinkedTokenSource($Token, [Threading.CancellationToken]::None)
                try {
                    $checkTime = Get-WfRoundInstant (& $Clock)
                    Confirm-WfRoundWindow $round $checkTime
                    if ($checkTime -lt $afterRead) { throw 'Round clock moved backwards.' }
                    $remainingMs = [math]::Floor((($round.DeadlineInstant - $checkTime) / 1000000))
                    if ($remainingMs -lt 1 -or $remainingMs -gt 120000) { throw 'Invalid field deadline.' }
                    $active.CancelAfter([int]$remainingMs)
                    $originalConsent = $Consent
                    $readInstant = ${function:Get-WfRoundInstant}
                    $checkWindow = ${function:Confirm-WfRoundWindow}
                    $ask = {
                        $decision = & $originalConsent
                        $now = & $readInstant (& $Clock)
                        & $checkWindow $round $now
                        if ($now -lt $checkTime -or $active.IsCancellationRequested) { throw 'Field authorization expired.' }
                        $decision
                    }.GetNewClosure()
                    Read-WfControlled $profile $label $RunId $facts $ask $DnsHttps $UDP $IPv6 $active.Token
                    $final = Get-WfCheckedLocalBaseline $LocalBaselineReader $TargetId
                    if ($active.IsCancellationRequested -or !$final.Gateway -or $final.Gateway -cne $prior.Gateway -or
                        ($final.Dns -join '|') -cne ($prior.Dns -join '|') -or $final.Stamp -cne $prior.Stamp) {
                        throw 'Local authorization changed during collection.'
                    }
                } finally { $active.Dispose() }
            } else {
                Read-WfControlled $profile $label $RunId $facts $Consent $DnsHttps $UDP $IPv6 $Token
            }
        }
    }
    if ($OfflineReport) {
        # Without a trusted baseline these two comparisons cannot be observed.
        foreach ($key in @('terminal.network.gateway_matches','terminal.network.dns_matches')) {
            [void]$facts.Remove($key)
            [void]$facts.Remove('error:'+$key)
        }
    }
    if ($Token.IsCancellationRequested) {throw 'Cancelled before reporting.'}
    if ($round) {
        $sampled = & $Clock
        $endUtc = Get-WfRoundInstant $sampled
        Confirm-WfRoundWindow $round $endUtc
        if ($UseLocalBaseline -and $endUtc -lt $afterRead) {throw 'Collection time cannot be correlated; rerun the check.'}
        $elapsed = ($endUtc - $startUtc) / 1000000000
    } else {
        $sampled = Get-WfUtc
        $endUtc = [DateTimeOffset]::Parse($sampled, [Globalization.CultureInfo]::InvariantCulture)
        $elapsed = ($endUtc - $startUtc).TotalSeconds
    }
    if ($endUtc -lt $startUtc -or $elapsed -gt 120 -or $timer.Elapsed.TotalSeconds -gt 120) {
        throw 'Collection time cannot be correlated; rerun the check.'
    }
    $json = (New-WfStrictReport $RunId $TargetId $started $sampled $sampled $kind $facts) | ConvertTo-Json -Depth 5
    if ($ReportPath) {
        # The single requested report, UTF-8 without BOM, never overwrite.
        $enc = [Text.UTF8Encoding]::new($false)
        $blob = $enc.GetBytes($json + [Environment]::NewLine)
        $file = [IO.File]::Open((Get-WfLocalReportPath $ReportPath), [IO.FileMode]::CreateNew, [IO.FileAccess]::Write, [IO.FileShare]::None)
        try { $file.Write($blob, 0, $blob.Length) } finally { $file.Dispose() }
    } else { $json }
}

if ($MyInvocation.InvocationName -ne '.') { Invoke-WfCheck @PSBoundParameters }

package org.wayfinder.remote.p0

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.ImageDecoder
import android.net.ConnectivityManager
import android.net.Uri
import android.os.Bundle
import android.os.CancellationSignal
import android.os.SystemClock
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.core.content.edit
import androidx.core.net.toUri
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.lifecycleScope
import androidx.lifecycle.repeatOnLifecycle
import java.net.URI
import java.security.SecureRandom
import java.time.Instant
import java.util.concurrent.CompletableFuture
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicLong
import kotlinx.coroutines.launch
import org.wayfinder.remote.p0.ProductRuntime as Runtime
import org.wayfinder.remote.p0.ui.v1.WfNoticeId
import org.wayfinder.remote.p0.ui.v1.WfV1Access
import org.wayfinder.remote.p0.ui.v1.WfV1Appearance
import org.wayfinder.remote.p0.ui.v1.flow.ProductStrictWriteLabels
import org.wayfinder.remote.p0.ui.v1.flow.WfPairIntent
import org.wayfinder.remote.p0.ui.v1.messageId
import org.wayfinder.remote.p0.ui.v1.wfTrialListed
import org.wayfinder.remote.p0.ui.v1.wfV1ViewExpiries

class MainActivity : ComponentActivity() {
    private val reads = ProductReadSession()
    // Cancellation and identity notifications belong to this foreground owner, never to a process singleton.
    private val snapshots by lazy { newSnapshotClient() }
    private var status by reads.status
    private var domain by reads.connection.domain
    private var issuer by reads.connection.issuer
    private var router by reads.connection.router
    private var pin by reads.connection.pin
    private var client by reads.connection.client
    private var busy by reads.busy
    private var loggedIn by reads.connection.loggedIn
    private var canRefresh by reads.connection.refreshable
    private var panel by reads.panel
    private var productAuthority: ProductAuthorityLease?
        get() = reads.proof.value
        set(value) {
            if (reads.proof.value === value) return
            workspace.clearWorkspace()
            if (recoveryFlow.role == RecoveryRole.OLD_PHONE) leaveRecoveryForm()
            reads.replaceProof(value) { Runtime.pairing.clear() }
        }
    private var productLocked by reads.locked
    private var unlockSignal: CancellationSignal? = null
    private var unlockNonce: ByteArray? = null
    private val appLock get() = environment.appLock
    private val connectionPrefs get() = environment.connectionPreferences
    private var productViews by reads.pages
    private var renewalFailure by reads.failure
    private var watchGaps by reads.gaps
    private var renewalGap by reads.renewalGap
    private val readInterruption get() = reads.interruption
    private val renewalPending get() = productAuthority != null && readInterruption != null
    private var renewedPages by reads.staged
    private var draftNotice by reads.draftNotice
    // Why the router or the login service last turned this phone away.
    private var refusal by mutableStateOf<FailureKind?>(null)
    private var needsUnbind by mutableStateOf(false)
    private var frozenLoginOwnsConnection = false
    private var strictCatalog by reads.strict.strictCatalog
    // The terminal page the exit choices were read from, to tell whether they still apply.
    private var strictAnchor by reads.strict.strictAnchor
    private var strictImpact by reads.strict.strictImpact
    private var strictNotice by reads.strict.strictNotice
    private var strictTarget by reads.strict.strictTarget
    private var strictOperation by reads.strict.strictOperation
    private var strictOrigin by reads.strict.strictOrigin
    private var strictWriteOpen by reads.strict.strictWriteOpen

    private fun showStrictReceipt(origin: StrictOrigin) {
        strictOrigin = origin
        strictWriteOpen = true
    }

    private var strictWriteNotice by reads.strict.strictWriteNotice
    private val strictReceiptVault by lazy { ProductReceiptVault.strict(applicationContext) }
    private val maintenanceVault by lazy { ProductReceiptVault.maintenance(applicationContext) }
    private var storedOutcome by reads.maintenance.storedOutcome
    private var storedQueryFailed by reads.maintenance.storedQueryFailed
    private var coldStrictReceipt by reads.strict.coldStrictReceipt
    private var coldReceiptSettled by reads.strict.coldReceiptSettled
    private var invitation by reads.connection.invitation
    private var phoneAlias by reads.connection.phoneAlias
    private var pairReceipt by mutableStateOf<PairReceipt?>(null)
    private var productPairSheet by mutableStateOf(false)
    private var productPairReadGeneration = 0L
    private var productCaptureIssue by mutableStateOf<ProductCaptureIssue?>(null)
    private var productImpactSheet by reads.strict.productImpactSheet
    private var operationPrompt:CancellationSignal?=null
    private var maintenancePrompt: CancellationSignal? = null
    private var productInvite by reads.invite
    private var inviteApproval by mutableStateOf<InviteApproval?>(null)
    private var inviteSignal: CancellationSignal? = null
    private var maintenanceState by reads.maintenance.maintenanceState
    private var productPlanSource by reads.maintenance.productPlanSource
    private var productPlanTarget by reads.maintenance.productPlanTarget
    private var productPlanKind by reads.maintenance.productPlanKind
    // Keep only the paused-check marker across a disconnect. A receipt may
    // still be queried or rolled back, but old read authority cannot be reused.
    private var productPlanKeepsPause by reads.maintenance.productPlanKeepsPause
    private var productPlanCatalog by reads.maintenance.productPlanCatalog
    private var watching by reads.watching
    private val watchEpoch=AtomicLong()
    private var watchDetails: SnapshotClient? = null
    private var watchedTopic: Pair<P2Capability, String>? = null
    private var recoveryPresentation by mutableStateOf(ProductRecoveryPresentation())
    private var recoveryFlow: ProductRecoveryFlow
        get() = recoveryPresentation.flow
        set(value) { recoveryPresentation = recoveryPresentation.copy(flow = value) }
    private var p4Pending by mutableStateOf<ReplacementReceipt?>(null)
    private var p4FormGeneration by reads.maintenance.p4FormGeneration
    private var credentialStage by reads.maintenance.credentialStage
    private var feedStage by reads.maintenance.feedStage
    private val bindingVault by lazy { DeviceBindingVault(applicationContext) }
    private val credentials by lazy { ProductSessionCredentials(bindingVault) }
    private val workspace by lazy { ViewModelProvider(this)[ProductWorkspaceViewModel::class.java] }
    private val setupOwner by lazy { ViewModelProvider(this)[TrustedSetupViewModel::class.java] }
    private val setup get() = setupOwner.flow
    private val environment by lazy { ProductWorkspaceEnvironment(applicationContext) }
    private var persistedBinding: Boolean
        get() = Runtime.persistedBinding
        set(value) { Runtime.persistedBinding = value }
    private var protectedLocalStorage by mutableStateOf(false)
    private var productWelcome by mutableStateOf(false)
    private var productGuideRequested by mutableStateOf(false)
    private var openSetupFirst by mutableStateOf(false)
    private var setupForRecovery by mutableStateOf(false)
    private var p4Reply by mutableStateOf<RecoveryReply?>(null)
    private var p4Factor by mutableStateOf<FactorPrompt?>(null)
    @Volatile private var p4FactorWait:CompletableFuture<String>?=null
    private var scannedQr by mutableStateOf<QrPairing?>(null)
    private val diagnosticExport = DiagnosticExportState()
    private var diagnosticDisplay by mutableStateOf(diagnosticExport.display())
    private var diagnosticLauncher: androidx.activity.result.ActivityResultLauncher<String>? = null
    // Preserve the original automatic registration slot for the other
    // ActivityResult contracts. An uncorrelated legacy result cannot save.
    @Suppress("unused")
    private val legacyDiagnosticPicker = registerForActivityResult(ActivityResultContracts.CreateDocument("application/json")) { _ -> }
    private val qrScan = LiveQrScan(
        this, { setupOwner },
        current = {
            !busy && !background && !isDestroyed && !isFinishing &&
                productPairSheet && !productLocked && !needsUnbind && setup.step == null
        },
        parse = { scannedPairCode(it, true, Instant.now()) },
        accept = ::presentScannedCode,
        report = { issue -> productCaptureIssue = issue },
        pickPhoto = { dispatchConnection(ConnectionIntent.PHOTO) },
        dismiss = ::closeProductPairSheet,
    )
    private val photoQr = registerForActivityResult(ActivityResultContracts.PickVisualMedia()) { path ->
        if (!consumeCapture(SetupCapture.PHOTO) || !productPairSheet) return@registerForActivityResult
        when {
            path == null -> productCaptureIssue = ProductCaptureIssue.PHOTO_CANCELED
            path.scheme != "content" -> productCaptureIssue = ProductCaptureIssue.PHOTO_UNAVAILABLE
            else -> readQrBitmap { decodeQrImage(ImageDecoder.createSource(contentResolver, path)) }
        }
    }
    private val foregroundEpoch = AtomicLong()
    private val foregroundRead = ProductForegroundRead()
    private val savedOwner = Any()
    private val defaultPath by lazy {
        DefaultPathMonitor(getSystemService(ConnectivityManager::class.java),::changedDefaultPath)
    }
    @Volatile private var background = true
    private var foregroundVisible by mutableStateOf(false)

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        status = getString(R.string.wf_host_signed_out)
        window.addFlags(WindowManager.LayoutParams.FLAG_SECURE)
        // A recreated activity may still receive the camera result; a fresh start has none.
        discardLegacyPairingPhoto(this)
        productLocked = appLock.locked()
        needsUnbind = connectionPrefs.getBoolean("needsUnbind", false)
        if (needsUnbind) refusal = FailureKind.REVOKED
        if (productLocked) Runtime.pairing.clear()
        if (productLocked || needsUnbind) {
            setup.exit()
            setupOwner.capture = null
        } else if (setupOwner.capture != null) {
            productPairSheet = true
        }
        persistedBinding = bindingVault.hasSaved()
        Runtime.session?.let {
            showBinding(it.binding,it.clientId)
            status=getString(R.string.wf_edition_signed_in)
            panel=P0StatusPanel.ready()
        }
        syncLogin()
        val loginDraft = if (!productLocked && Runtime.session == null)
            productPendingLoginDraft(Runtime.pending, Instant.now()) else null
        if (loginDraft != null) {
            showBinding(loginDraft.binding, loginDraft.clientId)
            openSetupFirst = true
            status = getString(R.string.wf_host_login_browser)
        }
        productWelcome=Runtime.session==null && !persistedBinding && loginDraft==null && !needsUnbind
        observeWorkspace()
        observeSetup()
        setContent {
            val scan = qrScan.request
            val blocked = scan != null &&
                (!productPairSheet || productLocked || needsUnbind || setupOwner.presentation != null)
            if (blocked) LaunchedEffect(scan) {
                if (scan === qrScan.request) closeProductPairSheet()
            }
            WayfinderScreen(screen.value, if (blocked) null else scan)
        }
        process(intent)
    }

    private var deviceState by reads.device

    private fun refreshDevicePresentation() {
        deviceState = ProductDeviceDisplay(
            canConfirm = LocalDeviceConfirmation.available(this),
            strictStored = strictReceiptVault.hasHandle(), strictRecent = strictReceiptVault.recent(),
            strictAvailable = strictReceiptVault.available(), maintenanceRecent = maintenanceVault.recent(),
            maintenanceAvailable = maintenanceVault.available(),
        )
    }

    private fun newSnapshotClient() = SnapshotClient(Runtime.http, ::observeIdentity)

    private fun observeIdentity(binding: Binding): ProductIdentityAttempt? {
        fun scope(): ProductIdentityScope? {
            val current = Runtime.session ?: return null
            // Initial sign-in and pairing already have their own approval flow.
            if (current.binding != binding || productAuthority == null || background || productLocked) return null
            return ProductIdentityScope(current.recoveryPresentationIdentity, reads.presentationKey,
                Runtime.epoch.get(), foregroundEpoch.get())
        }
        val started = scope() ?: return null
        return ProductIdentityAttempt(started, { update ->
            runOnUiThread { if (!isFinishing && !isDestroyed) update() }
        }, ::scope, ::withdrawWorkspace)
    }

    private fun withdrawWorkspace(failure: LoginFailure) {
        val session = Runtime.session ?: return
        // Retire the old completion ticket before its ordinary error callback can draw over this screen.
        if (failure.kind == FailureKind.APPROVAL_REQUIRED) {
            Runtime.epoch.incrementAndGet()
            interruptRemotePresentation()
            invalidateDiagnostic()
            busy = false
        }
        // Revocation, freezing and rejected logins retire the session even during an active watch.
        noteRefusal(session, failure)
        panel = P0StatusPanel(P0ReadPhase.RECHECK)
        status = failureText(failure)
        syncLogin()
    }

    private fun observeWorkspace() {
        workspace.clearWorkspace()
        workspace.setMode(environment.initialMode())
        workspace.restoreReducedMotion(environment.initialReducedMotion())
        lifecycleScope.launch {
            repeatOnLifecycle(Lifecycle.State.STARTED) {
                reads.observeDeadlines(this) {
                    wfV1ViewExpiries(productViews.values, Instant.now()) + listOfNotNull(
                        strictOperation?.preview?.expiresAt, strictOperation?.receipt?.confirmBy,
                        strictOperation?.trialRead?.checked?.plusSeconds(PRODUCT_OBSERVATION_SECONDS)?.plusMillis(1),
                        maintenanceState.plan?.expires, maintenanceState.outcome?.confirmBy,
                        maintenanceState.trial?.guardedAt?.plusSeconds(PRODUCT_OBSERVATION_SECONDS)?.plusMillis(1),
                        credentialStage?.expiresAt, feedStage?.credentialExpiresAt,
                    )
                }
                reads.observe(
                    this, renew = ::renewProductAuthority, replace = ::replacePages, refresh = ::refreshInBackground,
                    restored = { session ->
                        if (Runtime.session === session && !busy && emptyConnectionForm()) requestForegroundRead()
                    },
                    expireLogin = { session ->
                        if (!background && Runtime.session === session && session.signInRequired)
                            withdrawWorkspace(LoginFailure(FailureLabel.LOGIN_REJECTED, FailureKind.ACCESS_REJECTED))
                    },
                    publicFingerprint = environment::fingerprint,
                    diagnosticBinding = { proof, session ->
                        productDiagnosticBinding(proof, session, {
                            !background && !productLocked && !watching && !renewalPending && productAuthority === proof
                        }, credentials::freshToken, ::newSnapshotClient)
                    },
                    expire = {
                        stopWatching()
                        forgetProductAuthority()
                        panel = P0StatusPanel(P0ReadPhase.READ_AGAIN)
                        status = getString(R.string.wf_workspace_lease_expired, renewalFailure).trim()
                    },
                    clearInvite = { expired ->
                        clearProductInvite()
                        if (expired) status = getString(R.string.wf_workspace_invite_expired)
                    },
                    expirePair = {
                        pairReceipt = null
                        closeProductPairSheet()
                        if (!background && !busy) status = getString(R.string.wf_workspace_pair_expired)
                    },
                )
                androidx.compose.runtime.snapshotFlow { busy || watching }.collect { waiting ->
                    if (!waiting && !background) {
                        refreshDevicePresentation()
                        resumeForegroundRead()
                    }
                }
            }
        }
    }

    private fun workspaceState(): ProductWorkspaceUiState {
        val current = Runtime.session
        val now = Instant.now()
        return workspace.present(
            productLocked, refusal, persistedBinding || runCatching { input() }.isSuccess,
            loggedIn && current != null, current?.signInRequired == true,
            current?.awaitingApprovalUntil?.isAfter(now) == true, productWelcome,
            productGuideRequested, openSetupFirst, foregroundVisible && !background, productAuthority, productViews,
            readInterruption, recoveryPresentation, current?.recoveryPresentationIdentity,
            SystemClock.elapsedRealtime(), now,
        )
    }

    private fun dispatchWorkspace(action: ProductWorkspaceIntent) {
        if (background || isDestroyed || isFinishing || setup.step != null) return
        val state = workspaceState()
        workspace.dispatch(action, state, busy) { intent ->
            when (intent) {
                is ProductWorkspaceIntent.Read -> readTyped(intent.action, "catalog")
                is ProductWorkspaceIntent.Observe -> watchTyped(intent.action, "catalog")
                is ProductWorkspaceIntent.Earlier -> readEarlierEvents(intent.cursor)
                is ProductWorkspaceIntent.SetReducedMotion -> environment.saveReducedMotion(intent.enabled)
                ProductWorkspaceIntent.StopObserve -> stopWatching()
                ProductWorkspaceIntent.Synchronize -> synchronizeProductHome()
                ProductWorkspaceIntent.Retry -> when {
                    productLocked -> unlockProduct()
                    loggedIn && state.entry != ProductEntry.NEEDS_SIGN_IN -> recheckProductAuthority(loadHome = true)
                    refusal == FailureKind.FROZEN && !frozenLoginOwnsConnection -> openLogin()
                    !loggedIn && persistedBinding -> restoreBinding()
                    else -> openLogin()
                }
                ProductWorkspaceIntent.SignIn -> openLogin()
                ProductWorkspaceIntent.Configure -> openProductSetup(false)
                ProductWorkspaceIntent.Scan, ProductWorkspaceIntent.Photo -> {
                    openProductPairSheet()
                    if (intent == ProductWorkspaceIntent.Scan) qrScan.start() else pickProductPairPhoto()
                }
                ProductWorkspaceIntent.Recover -> openProductSetup(true)
                ProductWorkspaceIntent.ReturnToBinding -> {
                    val unrelated = refusal == FailureKind.REVOKED && !needsUnbind
                    clear(forgetConnection = false)
                    openProductSetup(false)
                    if (unrelated) status = getString(R.string.wf_host_check_saved_router)
                }
                ProductWorkspaceIntent.CloseRecoveryNotice -> recoveryPresentation = recoveryPresentation.closeNotice()
            }
        }
    }

    private fun chooseAppearance(value: WfV1Appearance) {
        workspace.setMode(value)
        environment.saveMode(value)
    }

    private fun openNotice(id: WfNoticeId?) {
        if (workspaceState().access == WfV1Access.AUTHORIZED)
            reads.notices.select(lifecycleScope, id, environment::notices)
    }

    private val pairSheetState by derivedStateOf {
        if (productPairSheet && (pairReceipt != null || scannedQr != null))
            productPairSheetState(scannedQr, pairReceipt, false) else null
    }

    private val screen by lazy {
        derivedStateOf {
            reads.displayTick
            productScreen()
        }
    }

    private fun productScreen(): ProductScreen {
        val state = workspaceState()
        val proof = productAuthority?.takeIf { state.access == WfV1Access.AUTHORIZED }
        val now = Instant.now()
        val diagnostic = reads.diagnostic?.takeUnless { renewalPending }?.let { source ->
            val id = source.grant()?.nodeId
            val row = state.pages[P2Capability.PROXIES]?.rows?.singleOrNull { it.id == id }
            if (row != null) source.forSelectedRow(row)?.let { row to it } else null
        }
        val phones = proof?.let { live -> phoneDisplay(state, live)?.let { it to phoneEvents(it, live) } }
        val projection = workspace.actions(state, reads, now, SystemClock.elapsedRealtime())
        val strict = if (proof != null && projection != null)
            projection.strict(Runtime.session?.binding) to strictEvents(proof) else null
        val maintenance = if (proof != null && projection != null && proof.grants.maintenance) {
            val kind = productPlanKind
            val chain = currentChainReview()
            projection.maintenance(
                if (kind == P3Kind.REFRESH_FEED) currentFeedReview() else null, chain,
                if (kind == P3Kind.REPLACE_CREDENTIAL) currentCredentialReview() else null,
                currentPausedCheck(), reviewNames(maintenanceState, proof, chain, now),
            ) to maintenanceEvents(proof)
        } else null
        val notice = draftNotice.takeIf { proof != null }
        return ProductScreen(connectionDisplay(), connectionEvents(), reads.presentationKey, state,
            workspace.appearance, workspace.routes, reads.notices.content, panel, status, watching,
            renewalPending, productLocked, ::dispatchWorkspace, ::chooseAppearance, ::openNotice, notice,
            { if (draftNotice == notice && productAuthority === proof) draftNotice = null },
            diagnostic, recoveryDisplay(), recoveryEvents(), phones,
            inviteApproval.takeIf { proof != null && !renewalPending }, strict, maintenance, setupDisplay())
    }

    private fun dismissStoredMaintenance() {
        if (busy || watching || !coldReceiptIsTerminal(storedOutcome?.phase)) return
        storedOutcome = null
        storedQueryFailed = false
        productViews = emptyMap()
        clearStrictPresentation()
        synchronizeProductHome()
    }

    private fun phoneDisplay(state: ProductWorkspaceUiState, live: ProductAuthorityLease?): PhoneDisplay? {
        val session = Runtime.session ?: return null
        val packet = state.pages[P2Capability.OVERVIEW] ?: return null
        val proof = live ?: return null
        val revoker = reads.fingerprint?.takeIf {
            "device.revoke" in proof.grants.actions && proof.grants.snapshotDetails
        }
        val invite = productInvite?.takeIf {
            it.actor == revoker && !renewalPending && it.allowed(session.recoveryPresentationIdentity,
                proof.grants, packet, Instant.now(), SystemClock.elapsedRealtime())
        }
        return PhoneDisplay(packet, busy || watching || renewalPending || maintenanceActive(),
            revoker, state.available, invite, session.binding, inviteApproval != null, status)
    }

    private fun phoneEvents(view: PhoneDisplay, proof: ProductAuthorityLease): PhoneEvents {
        val scope = entryScope()
        fun current() = scopeActive(scope) && productAuthority === proof && !renewalPending &&
            proof.valid(SystemClock.elapsedRealtime()) && productViews[P2Capability.OVERVIEW] === view.packet
        return PhoneEvents(
            revoke = { phone ->
                val actor = view.revoker
                if (current() && actor != null && actor == reads.fingerprint)
                    revokePhone(proof, view.packet, phone, actor)
            },
            recover = { if (current() && oldPhoneIdentity() != null) selectRecoveryRole(RecoveryRole.OLD_PHONE) },
            sendInvite = { code ->
                if (current() && view.invite != null && view.invite === productInvite)
                    manageInvite(proof, view.packet, view.invite, code)
            },
            discard = { if (view.invite === productInvite) clearProductInvite() },
        )
    }

    private fun freshToken(session: ProductSession) = credentials.freshToken(session)

    // Queued timer work must not rotate a newer grant or a signed-out connection.
    private fun refreshInBackground(session: ProductSession, expected: Token) {
        Runtime.renewal.execute {
            synchronized(session) {
                if (background || productLocked || Runtime.session !== session || session.token !== expected || session.signInRequired)
                    return@execute
                runCatching { freshToken(session) }
            }
            runOnUiThread { syncLogin() }
        }
    }

    private fun revokePhone(proof:ProductAuthorityLease, packet:P2ReadSnapshot, phone:ProductPhone, actor:String) {
        val session=Runtime.session ?: return
        if (busy || watching || renewalPending || maintenanceActive() || !phone.revocableBy(packet,actor) ||
            !proof.grants.snapshotDetails || "device.revoke" !in proof.grants.actions ||
            runCatching { input() }.getOrNull()!=session.binding || session.clientId!=client.trim()) return
        if (!LocalDeviceConfirmation.available(this)) {
            status=getString(R.string.wf_host_revoke_security_required)
            return
        }
        val epoch=Runtime.epoch.get()
        val foreground=foregroundEpoch.get()
        val signal=CancellationSignal()
        fun live() = !background && !productLocked && !signal.isCanceled &&
            Runtime.session===session && Runtime.epoch.get()==epoch && foregroundEpoch.get()==foreground &&
            productAuthority===proof && proof.valid(SystemClock.elapsedRealtime()) &&
            productViews[P2Capability.OVERVIEW]===packet && proof.capabilities.has(P2Capability.OVERVIEW)
        if (!live()) return
        busy=true
        operationPrompt=signal
        status=getString(R.string.wf_host_revoke_check)
        Runtime.io.execute {
            val attempt=runCatching {
                snapshots.revokeProductDevice(session.binding,freshToken(session),Runtime.keys,actor,phone.id,
                    ::live) { challenge ->
                    awaitSignedConsent(signal,challenge.expiresAt,challenge::signingBytes,::live)
                }
            }
            val done=attempt.getOrNull()
            show(epoch) {
                val current=live() && operationPrompt===signal
                if (operationPrompt===signal) cancelOperationPrompt()
                if (!current) return@show
                if (done==false) {
                    status=getString(R.string.wf_host_revoke_cancelled)
                    return@show
                }
                forgetProductAuthority()
                clearP4Presentation()
                if (done==true && phone.self) {
                    retireLogin(session, FailureKind.REVOKED)
                    panel=P0StatusPanel(P0ReadPhase.NO_SESSION)
                    status=getString(R.string.wf_host_revoke_self_done)
                } else {
                    panel=P0StatusPanel(P0ReadPhase.RECHECK)
                    productInvite = inviteAfterRevocation(done == true, actor, phone, session.recoveryPresentationIdentity,
                        proof.grants, packet, SystemClock.elapsedRealtime())
                    if (refreshAfterRevocation(done, phone.self)) {
                        if (productInvite != null) verifyPhonesAfterChange(session, epoch, foreground, null)
                        else requestForegroundRead()
                    }
                    status=if (productInvite != null) getString(R.string.wf_host_revoke_lost_verify)
                        else if (done==true) getString(R.string.wf_host_revoke_received)
                        else getString(R.string.wf_host_revoke_unknown, attempt.exceptionOrNull()?.let { failureText(it) }.orEmpty()).trim()

                }
            }
        }
    }

    private fun verifyPhonesAfterChange(session: ProductSession, epoch: Long, foreground: Long, viewer: InviteResult.Confirmed?) {
        // Start after the current operation leaves its busy state.
        window.decorView.post {
            if (!isDestroyed && !isFinishing && Runtime.session === session && Runtime.epoch.get() == epoch &&
                foregroundEpoch.get() == foreground) recheckProductAuthority(verifyViewer = viewer)
        }
    }

    private fun clearProductInvite() {
        productInvite?.receipt?.clear()
        productInvite = null
        inviteApproval?.answer?.complete(false)
        inviteApproval = null
        if (inviteSignal != null && operationPrompt === inviteSignal) cancelOperationPrompt()
        inviteSignal = null
    }

    private fun manageInvite(proof: ProductAuthorityLease, packet: P2ReadSnapshot, invite: ProductInvite, code: String?) {
        val session = Runtime.session ?: return
        if (busy || watching || maintenanceActive() ||
            runCatching { input() }.getOrNull() != session.binding || client.trim() != session.clientId) return
        if (!LocalDeviceConfirmation.available(this)) {
            status = getString(R.string.wf_host_invite_security_required)
            return
        }
        val epoch = Runtime.epoch.get()
        val foreground = foregroundEpoch.get()
        val signal = CancellationSignal()
        fun live() = !background && !productLocked && !renewalPending && !signal.isCanceled &&
            Runtime.session === session && Runtime.epoch.get() == epoch && foregroundEpoch.get() == foreground &&
            productAuthority === proof && proof.valid(SystemClock.elapsedRealtime()) && proof.capabilities.has(P2Capability.OVERVIEW) &&
            productViews[P2Capability.OVERVIEW] === packet && productInvite === invite &&
            invite.allowed(session.recoveryPresentationIdentity, proof.grants, packet, Instant.now(), SystemClock.elapsedRealtime())
        if (!live()) return
        busy = true
        operationPrompt = signal
        inviteSignal = signal
        status = if (code == null) getString(R.string.wf_host_invite_check) else getString(R.string.wf_host_invite_check_phone)
        Runtime.io.execute {
            var approved = false
            val attempt = runCatching {
                if (!live()) return@runCatching null
                snapshots.manageProductInvite(session.binding, freshToken(session), Runtime.keys,
                    invite, code, ::live, SystemClock::elapsedRealtime) { challenge, candidate ->
                    val reviewed = candidate == null || packet.details.phones?.none { it.id == candidate.id } == true &&
                        awaitInviteReview(candidate,
                            minOf(challenge.expiresAt, invite.receipt?.expiresAt ?: challenge.expiresAt), ::live)
                    approved = reviewed && awaitSignedConsent(signal, challenge.expiresAt, challenge::signingBytes, ::live)
                    approved
                }
            }
            val result = attempt.getOrNull()
            fun discardResult() {
                if (result is InviteResult.Issued) result.receipt.clear()
            }
            show(epoch, ::discardResult) {
                val current = live() && operationPrompt === signal
                if (operationPrompt === signal) cancelOperationPrompt()
                if (inviteSignal === signal) inviteSignal = null
                if (!current) {
                    discardResult()
                    if (approved && productInvite === invite) clearProductInvite()
                    return@show
                }
                val failure = attempt.exceptionOrNull()
                if (failure != null && sessionRefused(failure)) {
                    noteRefusal(session, failure)
                    forgetProductAuthority()
                    panel = P0StatusPanel(P0ReadPhase.RECHECK)
                    status = failureText(failure)
                    return@show
                }
                when (result) {
                    is InviteResult.Issued -> {
                        productInvite = invite.issued(result.receipt)
                        status = getString(R.string.wf_host_invite_issued)
                    }
                    is InviteResult.Confirmed -> {
                        forgetProductAuthority()
                        panel = P0StatusPanel(P0ReadPhase.RECHECK)
                        status = getString(R.string.wf_host_invite_accepted)
                        verifyPhonesAfterChange(session, epoch, foreground, result)
                    }
                    null -> {
                        if (approved) clearProductInvite()
                        status = when {
                            approved -> getString(R.string.wf_host_invite_unknown)
                            attempt.isSuccess -> getString(R.string.wf_host_invite_cancelled)
                            else -> getString(R.string.wf_host_invite_unverified)
                        }
                    }
                }
            }
        }
    }

    private fun awaitInviteReview(candidate: InviteCandidate, expires: Instant, live: () -> Boolean): Boolean {
        val prompt = InviteApproval(candidate, expires)
        runOnUiThread {
            if (live() && expires.isAfter(Instant.now())) inviteApproval = prompt
            else prompt.answer.complete(false)
        }
        return try {
            awaitConsentAnswer(prompt.answer, expires, live)
        } finally {
            runOnUiThread { if (inviteApproval === prompt) inviteApproval = null }
        }
    }

    private fun lockProduct() {
        if (productLocked || busy || background ||
            productAuthority?.valid(SystemClock.elapsedRealtime()) != true) return
        if (!LocalDeviceConfirmation.available(this)) {
            status = getString(R.string.wf_host_lock_unsupported)
            return
        }
        invalidateDiagnostic()
        val locked = appLock.lock()
        interruptRemotePresentation()
        synchronized(Runtime) { Runtime.pending = null }
        productLocked = appLock.locked()
        if (!locked) {
            // Memory is blocked immediately. If durable lock could not be
            // proven, discard the active session and do not claim it locked.
            synchronized(Runtime) {
                Runtime.epoch.incrementAndGet()
                Runtime.session = null
            }
            syncLogin()
            status = getString(R.string.wf_host_lock_save_failure)
            return
        }
        openSetupFirst = false
        status = getString(R.string.wf_host_locked)
    }

    private fun unlockProduct() {
        if (!productLocked || unlockSignal != null || background) return
        if (!LocalDeviceConfirmation.available(this)) {
            status = getString(R.string.wf_host_unlock_unsupported)
            return
        }
        val signal = CancellationSignal()
        val nonce = ByteArray(32).also { SecureRandom().nextBytes(it) }
        unlockSignal = signal
        unlockNonce = nonce
        val started = LocalDeviceConfirmation.promptUnlock(this, { nonce.copyOf() }, signal) { verified ->
            if (unlockSignal !== signal || isDestroyed || isFinishing) return@promptUnlock
            unlockSignal = null
            unlockNonce = null
            nonce.fill(0)
            if (!appLock.unlock(verified)) {
                status = getString(R.string.wf_host_unlock_not_verified)
                return@promptUnlock
            }
            productLocked = false
            forgetProductAuthority()
            openSetupFirst = false
            productWelcome = Runtime.session == null && !persistedBinding && !needsUnbind
            status = getString(R.string.wf_host_unlock_verify_access)
            requestForegroundRead()
        }
        if (!started) {
            cancelUnlock()
            status = getString(R.string.wf_host_unlock_launch_failure)
        }
    }

    private fun cancelUnlock() {
        unlockSignal?.cancel()
        unlockSignal = null
        unlockNonce?.fill(0)
        unlockNonce = null
    }

    override fun onDestroy() {
        clearProductInvite()
        diagnosticExport.invalidate()
        diagnosticLauncher?.unregister()
        diagnosticLauncher = null
        reads.notices.clear()
        cancelOperationPrompt()
        clearRecoveryMaterials()
        cancelUnlock()
        super.onDestroy()
    }

    private fun strictEvents(proof: ProductAuthorityLease): StrictEvents {
        val scope = entryScope()
        val operation = strictOperation
        fun current() = scopeActive(scope) && proof === productAuthority && proof.valid(SystemClock.elapsedRealtime())
        fun matches() = current() && proof.grants.strictWrite && operation != null &&
            operation === strictOperation && operation.binding == Runtime.session?.binding
        return StrictEvents(
            inspect = { item, action -> if (current()) inspectStrict(item, action) },
            open = { if (matches() && !busy) showStrictReceipt(it) },
            close = { if (matches()) strictWriteOpen = false },
            submit = { intent, arm ->
                if (matches() && strictWriteOpen && !busy && operation != null) {
                    val step = strictStep(intent, operation, Instant.now())
                    if (step == ProductWriteStep.STATUS && operation.trialRequested && allowProductRead(P2Capability.STRICT))
                        recheckStrictTrial(operation)
                    else if (step != null) submitStrictWriteCommand(step, operation, arm)
                }
            },
            recheck = { if (matches() && operation != null) recheckStrictTrial(operation) },
            queryStored = { if (current() && strictOperation == null) queryProtectedStrictReceipt() },
        )
    }

    private fun inspectStrict(view: StrictDetailDisplay, action: StrictInspectionIntent) {
        val proof = productAuthority ?: return
        if (renewalPending || !allowProductRead(P2Capability.STRICT) ||
            productViews[P2Capability.STRICT] !== view.packet || !proof.grants.strictCatalog ||
            !proof.grants.strictPreview || proof.grants != view.packet.productGrants ||
            view.packet.rows.singleOrNull { it.id == view.request.target } !== view.row) return
        if (action is StrictInspectionIntent.Impact) {
            if (strictImpact === view.result && view.impact != null) productImpactSheet = action.visible
            return
        }
        if (busy || !canPreviewStrict()) return
        when (action) {
            StrictInspectionIntent.Options -> readProductStrictOptions(view.request)
            is StrictInspectionIntent.Preview -> if (view.options != null && strictCatalog === view.options &&
                    strictAnchor === view.packet && view.options.choices.singleOrNull { it == action.choice } != null)
                readProductStrictImpact(view.request, action.choice)
            StrictInspectionIntent.Plan -> if (!watching && !maintenanceActive() && !hasStoredMaintenance() &&
                    proof.grants.strictWrite && view.plan && strictCatalog === view.options &&
                    strictAnchor === view.packet && view.result != null && strictImpact === view.result)
                requestStrictWritePlan(view.request, view.result, view.row.alias)
            is StrictInspectionIntent.Impact -> Unit
        }
    }

    // A verified final state needs no saved query reference any more.
    private fun forgetSettledReceipt(phase: String?) {
        if (coldReceiptIsTerminal(phase)) strictReceiptVault.clear()
    }

    private fun clearStrictPresentation() {
        productImpactSheet = false
        strictWriteOpen = false
        strictWriteNotice = ""
        strictAnchor = null
        strictCatalog = null
        strictImpact = null
        strictNotice = ""
        strictTarget = null
    }

    private fun canPreviewStrict() = canStartAnotherStrictOperation(
        strictOperation, strictReceiptVault.hasHandle() && !coldReceiptSettled, Instant.now())

    private fun readProductStrictOptions(req: ProductStrictCatalogRequest) {
        if (!canPreviewStrict() || !req.valid()) return
        clearStrictPresentation()
        useProductInspection(req, getString(R.string.wf_host_trial_read_choices), {
            session, stillCurrent -> snapshots.queryProductStrictCatalog(session.binding, freshToken(session), Runtime.keys, req, stillCurrent)
        }) { value ->
            strictCatalog = value.takeIf { it.validFor(req) }
            strictAnchor = productViews[P2Capability.STRICT]
            strictNotice = if (strictCatalog != null) getString(R.string.wf_host_trial_choices_ready) else getString(R.string.wf_host_trial_no_choices)
        }
    }

    private fun readProductStrictImpact(selection: ProductStrictCatalogRequest, choice: ProductStrictChoice) {
        val options = strictCatalog ?: return
        if (!canPreviewStrict() || !options.validFor(selection) || choice !in options.choices) return
        val req = ProductStrictPreviewRequest(selection.target, choice.id, selection.revision)
        strictImpact = null
        productImpactSheet = false
        useProductInspection(selection, getString(R.string.wf_host_trial_check_impact), {
            session, stillCurrent -> snapshots.queryProductStrictPreview(session.binding, freshToken(session), Runtime.keys, req, stillCurrent)
        }) { value ->
            if (strictCatalog === options && value.validFor(req) && value.matches(options)) {
                strictImpact = value
                productImpactSheet = true
            }
            strictNotice = if (strictImpact != null) getString(R.string.wf_host_trial_impact_ready) else getString(R.string.wf_host_trial_impact_unknown)
        }
    }

    private fun requestStrictWritePlan(selection: ProductStrictCatalogRequest, provedImpact: ProductStrictPreviewResult, targetLabel: String) {
        val catalog = strictCatalog ?: return
        val session = Runtime.session ?: return
        if (!canPreviewStrict()) {
            strictWriteNotice = getString(R.string.wf_host_trial_prior_pending)
            return
        }
        val approvedPage = productViews[P2Capability.STRICT] ?: return
        val approvedTarget = approvedPage.rows.singleOrNull { it.id == selection.target }
        val labels = ProductStrictWriteLabels(targetLabel, catalog.activeLabel,
            catalog.choices.singleOrNull { it.id == provedImpact.after }?.label)
        if (approvedTarget?.alias != targetLabel || approvedTarget.state == "paused" || approvedTarget.details.kind == "pair" ||
            strictImpact !== provedImpact || !catalog.validFor(selection) ||
            !provedImpact.matches(catalog) || provedImpact.after !in catalog.writableChoices || !labels.complete ||
            catalog.choices.singleOrNull { it.id == provedImpact.after }?.let { wfTrialListed(catalog, it) } != true) return
        val requested = ProductWriteCommand(ProductWriteStep.PREVIEW, selection.target, provedImpact.after, selection.revision)
        runProductWriteOperation(requested, null, null) { response, _ ->
            val preview = response as? ProductWriteReply.Preview
            if (preview == null || !preview.agreesWith(provedImpact) || !preview.expiresAt.isAfter(Instant.now()) ||
                strictCatalog !== catalog || strictImpact !== provedImpact) {
                strictWriteNotice = getString(R.string.wf_host_trial_plan_unknown)
                return@runProductWriteOperation
            }
            val original = ProductStrictReview.from(session.binding, preview, approvedPage, catalog)
            if (original == null || original.labels != labels) {
                strictWriteNotice = getString(R.string.wf_psw_unverified)
                return@runProductWriteOperation
            }
            strictOperation = ProductStrictOperation(session.binding, preview, review = original)
            coldStrictReceipt = null
            productImpactSheet = false
            showStrictReceipt(StrictOrigin.PLAN)
            strictWriteNotice = ""
        }
    }

    private fun submitStrictWriteCommand(step: ProductWriteStep, expected: ProductStrictOperation, arm: () -> Unit) {
        val live = strictOperation ?: return
        if (expected !== live || Runtime.session?.binding != live.binding) return
        if (step.requiresLocalConfirmation && (live.review?.matches(live) != true || !LocalDeviceConfirmation.available(this))) {
            strictWriteNotice = getString(R.string.wf_host_trial_security_required)
            return
        }
        // A changed decision must be shown again before the user can keep it.
        if (step == ProductWriteStep.CONFIRM && !allowProductRead(P2Capability.STRICT)) return
        if (step == ProductWriteStep.TRIAL) {
            val target = productViews[P2Capability.STRICT]?.rows?.singleOrNull { it.id == live.preview.target } ?: return
            if (target.state == "paused" || live.review?.matches(target) != true) return
            val catalog = strictCatalog ?: return
            val impact = strictImpact ?: return
            if (!impact.matches(catalog) || !live.preview.agreesWith(impact) ||
                live.preview.after !in catalog.writableChoices ||
                catalog.choices.singleOrNull { it.id == live.preview.after }?.let { wfTrialListed(catalog, it) } != true) return
        }
        val idempotency = if (step == ProductWriteStep.TRIAL) java.util.UUID.randomUUID().toString() else ""
        val command = live.command(step, Instant.now(), idempotency) ?: return
        runProductWriteOperation(command, live, live.deadlineFor(step), arm) { result, checked ->
            val state = strictOperation ?: return@runProductWriteOperation
            if (state.preview !== live.preview || state.binding != live.binding) return@runProductWriteOperation
            val settled = checked ?: state.accept(result)
            strictOperation = settled
            forgetSettledReceipt(settled.receipt?.phase)
            strictWriteNotice = if (settled === state) getString(R.string.wf_host_trial_no_update) else getString(R.string.wf_host_trial_receipt_verified)
        }
    }

    private fun runProductWriteOperation(
        command: ProductWriteCommand, reference: ProductStrictOperation?, deadline: Instant?,
        arm: (() -> Unit)? = null, result: (ProductWriteReply, ProductStrictOperation?) -> Unit,
    ) {
        val session = Runtime.session ?: return
        val authority = productAuthority ?: return
        if (productLocked || busy || watching || background || !authority.grants.strictWrite ||
            ((maintenanceActive() || renewalPending) && command.step.requiresLocalConfirmation) ||
            (hasStoredMaintenance() && command.step in setOf(ProductWriteStep.TRIAL, ProductWriteStep.PREVIEW)) ||
            !authority.valid(SystemClock.elapsedRealtime()) || runCatching { input() }.getOrNull() != session.binding ||
            client.trim() != session.clientId || (reference != null && strictOperation !== reference)) return
        fun healthAllows() = !command.step.requiresBusinessHealth() ||
            !renewalPending && authority.strictWriteBlock(productViews, command.target, Instant.now(), reference) == null
        if (!healthAllows() || !command.valid() || command.step.requiresLocalConfirmation &&
            (deadline == null || !deadline.isAfter(Instant.now()) || !LocalDeviceConfirmation.available(this))) return
        val epoch = Runtime.epoch.get()
        val foreground = foregroundEpoch.get()
        val waiting = if (command.step.requiresLocalConfirmation) CancellationSignal() else null
        val capturedLimit = deadline?.let { SystemClock.elapsedRealtime() +
            java.time.Duration.between(Instant.now(), it).toMillis().coerceIn(0, 125_000) }
        fun current() = !background && !productLocked && foregroundEpoch.get() == foreground &&
            Runtime.epoch.get() == epoch && Runtime.session === session && productAuthority === authority &&
            authority.valid(SystemClock.elapsedRealtime()) && waiting?.isCanceled != true
        fun withinConsent() = current() && healthAllows() && (!command.step.requiresLocalConfirmation || !renewalPending) &&
            (deadline == null || deadline.isAfter(Instant.now())) &&
            (capturedLimit == null || SystemClock.elapsedRealtime() < capturedLimit)
        if (waiting != null) {
            operationPrompt = waiting
            strictOperation = requireNotNull(reference).begin(command.step)
        }
        busy = true
        strictWriteNotice = getString(R.string.wf_host_trial_authority_check)
        Runtime.io.execute {
            val attempt = runCatching {
                if (command.step == ProductWriteStep.CONFIRM) {
                    val live = requireNotNull(reference)
                    val previous = requireNotNull(live.trialRead)
                    val fresh = readStrictTrial(session, authority, live, ::withinConsent)
                    if (fresh?.trialRead?.sameDecision(previous) != true) return@runCatching ProductWriteReply.Unavailable
                }
                snapshots.runProductStrictWrite(session.binding, freshToken(session), Runtime.keys, command, ::withinConsent) { challenge ->
                    if (waiting == null || !awaitProductWriteConfirmation(waiting, challenge, ::withinConsent)) {
                        return@runProductStrictWrite false
                    }
                    if (command.step != ProductWriteStep.TRIAL) {
                        if (!withinConsent()) return@runProductStrictWrite false
                        if (command.step.canArmFeedback()) runOnUiThread { if (current()) arm?.invoke() }
                        return@runProductStrictWrite true
                    }
                    // Persist a query-only handle before the first trial is
                    // signed. Never write proof bytes or a resumable command.
                    val ref = reference ?: return@runProductStrictWrite false
                    val handle = ProductReceiptHandle.from(ref.preview, Instant.now()) ?: return@runProductStrictWrite false
                    val saved = runCatching {
                        strictReceiptVault.save(Runtime.keys, session.binding, handle) {
                            withinConsent() && challenge.expiresAt.isAfter(Instant.now())
                        }
                    }.isSuccess
                    if (!saved || !withinConsent()) return@runProductStrictWrite false
                    runOnUiThread { if (current()) arm?.invoke() }
                    true
                }
            }
            val checked = if (command.step == ProductWriteStep.TRIAL && reference != null) {
                val pending = reference.begin(command.step).accept(attempt.getOrDefault(ProductWriteReply.Unavailable))
                if (pending.pendingTrial(Instant.now()))
                    runCatching { readStrictTrial(session, authority, pending, ::current) }.getOrNull() else null
            } else null
            show(epoch) {
                val valid = current()
                if (operationPrompt === waiting && waiting != null) {
                    operationPrompt = null
                    waiting.cancel()
                }
                if (valid) {
                    result(attempt.getOrDefault(ProductWriteReply.Unavailable), checked)
                    attempt.exceptionOrNull()?.let { strictWriteNotice += " " + failureText(it) }
                }
            }
        }
    }

    private fun readStrictTrial(session: ProductSession, lease: ProductAuthorityLease,
        operation: ProductStrictOperation, current: () -> Boolean): ProductStrictOperation? {
        if (!lease.capabilities.has(P2Capability.STRICT)) return null
        return ProductStrictTrialRead.refresh(operation, session.binding, lease.grants, current, Instant::now, { query ->
            snapshots.runProductStrictWrite(session.binding, freshToken(session), Runtime.keys, query, current) { false }
        }, {
            snapshots.queryTyped(session.binding, freshToken(session), Runtime.keys,
                P2Capability.STRICT, "catalog", current)
        })
    }

    // Only a user-requested status query can restore a live decision after an interruption.
    private fun recheckStrictTrial(operation: ProductStrictOperation) {
        val session = Runtime.session ?: return
        val lease = productAuthority ?: return
        if (productLocked || busy || watching || background || !operation.trialRequested ||
            operation !== strictOperation || operation.binding != session.binding || !lease.grants.strictWrite ||
            !allowProductRead(P2Capability.STRICT) || runCatching { input() }.getOrNull() != session.binding ||
            client.trim() != session.clientId) return
        val epoch = Runtime.epoch.get()
        val foreground = foregroundEpoch.get()
        fun live() = !background && !productLocked && !watching && foregroundEpoch.get() == foreground &&
            Runtime.epoch.get() == epoch && Runtime.session === session && productAuthority === lease &&
            strictOperation === operation && lease.valid(SystemClock.elapsedRealtime())
        strictWriteNotice = getString(R.string.wf_psw_rechecking)
        busy = true
        Runtime.io.execute {
            val attempt = runCatching { readStrictTrial(session, lease, operation, ::live) }
            val settled = attempt.getOrNull()
            show(epoch) {
                if (!live()) return@show
                if (settled == null) {
                    strictOperation = operation.copy(outcomeUnknown = true, trialRead = null)
                    strictWriteNotice = getString(R.string.wf_host_trial_recheck_unknown, attempt.exceptionOrNull()?.let { failureText(it) }.orEmpty()).trim()
                    return@show
                }
                strictOperation = settled
                forgetSettledReceipt(settled.receipt?.phase)
                strictWriteNotice = if (settled.receipt?.phase == "awaitingConfirmation" && settled.trialRead == null)
                    getString(R.string.wf_psw_unverified) else getString(R.string.wf_host_trial_original_checked)
                if (!strictWriteOpen) showStrictReceipt(StrictOrigin.RECHECK)
            }
        }
    }

    private fun queryProtectedStrictReceipt() {
        val session = Runtime.session ?: return
        val lease = productAuthority ?: return
        if (productLocked || busy || watching || background || !lease.grants.strictWrite ||
            !lease.valid(SystemClock.elapsedRealtime()) || !strictReceiptVault.available() ||
            runCatching { input() }.getOrNull() != session.binding || client.trim() != session.clientId) return
        val epoch = Runtime.epoch.get()
        val foreground = foregroundEpoch.get()
        fun live() = !background && !productLocked && foregroundEpoch.get() == foreground && Runtime.epoch.get() == epoch &&
            Runtime.session === session && productAuthority === lease && lease.valid(SystemClock.elapsedRealtime())
        coldStrictReceipt = null
        busy = true
        strictWriteNotice = getString(R.string.wf_host_trial_querying_saved)
        Runtime.io.execute {
            val handle = strictReceiptVault.read(Runtime.keys, session.binding, ::live)
            val attempt = if (handle != null && live()) runCatching {
                snapshots.runProductStrictWrite(session.binding, freshToken(session), Runtime.keys, handle.command, ::live) { false }
            } else null
            val read = attempt?.getOrNull() as? ProductWriteReply.Receipt
            show(epoch) {
                if (!live()) return@show
                coldStrictReceipt = read
                coldReceiptSettled = coldReceiptIsTerminal(read?.phase)
                forgetSettledReceipt(read?.phase)
                strictWriteNotice = if (handle == null) getString(R.string.wf_host_trial_saved_missing)
                    else if (read == null) getString(R.string.wf_host_trial_saved_unknown, attempt?.exceptionOrNull()?.let { failureText(it) }.orEmpty()).trim()

                    else getString(R.string.wf_host_trial_saved_verified)
            }
        }
    }

    private fun awaitProductWriteConfirmation(
        signal: CancellationSignal, challenge: ProductWriteChallenge, eligible: () -> Boolean,
    ): Boolean = awaitSignedConsent(signal,challenge.expiresAt,challenge::signingBytes,eligible)

    private fun awaitSignedConsent(
        signal: CancellationSignal, expiresAt: Instant, signingBytes: () -> ByteArray, eligible: () -> Boolean,
    ): Boolean {
        val answer = CompletableFuture<Boolean>()
        runOnUiThread {
            if (operationPrompt !== signal || !eligible() || !expiresAt.isAfter(Instant.now())) {
                answer.complete(false)
            } else if (!LocalDeviceConfirmation.prompt(this, signingBytes, signal) { answer.complete(it) }) {
                answer.complete(false)
            }
        }
        return awaitConsentAnswer(answer, expiresAt, eligible)
    }

    private fun awaitConsentAnswer(answer: CompletableFuture<Boolean>, expiresAt: Instant, eligible: () -> Boolean): Boolean {
        while (eligible() && expiresAt.isAfter(Instant.now())) {
            try {
                return answer.get(100, TimeUnit.MILLISECONDS) && eligible() && expiresAt.isAfter(Instant.now())
            } catch (_: java.util.concurrent.TimeoutException) {
                // Foreground, local epoch and both clocks are checked again.
            } catch (_: Exception) {
                return false
            }
        }
        return false
    }

    private fun <T> useProductInspection(
        req: ProductStrictCatalogRequest, loading: String, request: (ProductSession, () -> Boolean) -> T, result: (T) -> Unit,
    ) {
        if (busy || background) return
        val session = Runtime.session ?: return
        val proof = productAuthority ?: return
        val current = productViews[P2Capability.STRICT] ?: return
        if (!proof.grants.strictPreview || !proof.grants.strictCatalog || !proof.valid(SystemClock.elapsedRealtime()) ||
            runCatching { input() }.getOrNull() != session.binding || client.trim() != session.clientId ||
            current.revision != req.revision || current.rows.none { it.id == req.target && it.details.kind != "pair" }) return
        stopWatching()
        val epoch = Runtime.epoch.get()
        val foreground = foregroundEpoch.get()
        fun live() = !background && Runtime.epoch.get() == epoch && foreground == foregroundEpoch.get() &&
            Runtime.session === session && productAuthority === proof && proof.valid(SystemClock.elapsedRealtime()) &&
            productViews[P2Capability.STRICT] === current
        busy = true
        strictTarget = req
        strictNotice = loading
        Runtime.io.execute {
            if (!live()) { show(epoch) {}; return@execute }
            try {
                val reply = request(session, ::live)
                show(epoch) { if (live()) result(reply) }
            } catch (failure: Exception) {
                show(epoch) {
                    if (live()) {
                        clearStrictPresentation()
                        strictTarget = req
                        strictNotice = getString(R.string.wf_host_trial_inspection_failed, failureText(failure))
                    }
                }
            }
        }
    }

    private fun retainReadHistory(failure: Throwable?, topics: Collection<P2Capability>, session: ProductSession): Boolean {
        if (background || productLocked || Runtime.session !== session) return false
        val same = runCatching { input() }.getOrNull() == session.binding && client.trim() == session.clientId
        watchGaps = watchGaps.failed(failure, topics, productViews, productAuthority, SystemClock.elapsedRealtime(), same)
            ?: return false
        clearProductInvite()
        strictOperation = strictOperation?.copy(trialRead = null)
        maintenanceState = maintenanceState.copy(trial = null)
        status = getString(R.string.wf_health_fetch_failed, failureText(failure))
        return true
    }

    private fun forgetProductAuthority() {
        storedOutcome = null
        storedQueryFailed = false
        clearProductInvite()
        discardProductDraft()
        productAuthority = null
        renewalGap = null
        watchGaps = ProductWatchGaps()
        recoveryPresentation = recoveryPresentation.authorityChanged()
        productViews = emptyMap()
        renewedPages = null
        clearStrictPresentation()
        coldStrictReceipt = null
        coldReceiptSettled = false
        strictOperation = submittedStrictOperation()
    }

    // Only a submitted operation outlives its proof; it can then only be queried.
    private fun submittedStrictOperation(): ProductStrictOperation? {
        val prior = strictOperation ?: return null
        if (!prior.trialRequested && prior.receipt == null) return null
        return prior.copy(outcomeUnknown = prior.outcomeUnknown || prior.receipt?.phase == "awaitingConfirmation",
            review = null, trialRead = null)
    }

    // Runs beside the io thread, so a long exchange or a system prompt does not let the proof lapse.
    private fun renewProductAuthority() {
        val session = Runtime.session ?: return
        val proof = productAuthority ?: return
        if (productLocked || background || reads.renewing || session.signInRequired ||
            runCatching { input() }.getOrNull() != session.binding || client.trim() != session.clientId) return
        val epoch = Runtime.epoch.get()
        val foreground = foregroundEpoch.get()
        // An open watch keeps its own page current.
        val loaded = productViews.keys.filter { it != watchedTopic?.first }
        val startingGaps = watchGaps
        fun current() = !background && !productLocked && foregroundEpoch.get() == foreground &&
            Runtime.epoch.get() == epoch && Runtime.session === session && productAuthority === proof
        reads.renewing = true
        Runtime.renewal.execute {
            val outcome = runCatching {
                val reader = environment.reader(session, credentials, ::current, newSnapshotClient())
                reader.renew(proof, loaded) { next ->
                    runOnUiThread {
                        val elapsed = SystemClock.elapsedRealtime()
                        if (current() && proof.valid(elapsed) && next.valid(elapsed)) proof.extend(next)
                    }
                }
            }
            runOnUiThread {
                reads.renewing = false
                if (isFinishing || isDestroyed || !current()) return@runOnUiThread
                outcome.fold({ applyRenewal(proof, it.authority, it.pages, it.failures, startingGaps) },
                    { renewalFailed(session, it) })
            }
        }
    }

    private fun applyRenewal(proof: ProductAuthorityLease, next: ProductAuthorityLease,
        pages: Map<P2Capability, P2ReadSnapshot>, failures: Map<P2Capability, Throwable>, startingGaps: ProductWatchGaps) {
        if (!next.valid(SystemClock.elapsedRealtime())) return
        renewalFailure = failures.values.firstOrNull(::transientFailure)?.let { getString(R.string.wf_host_renew_partial, failureText(it)) }.orEmpty()
        renewalGap = productReadGap(*failures.values.map(::readGap).toTypedArray())
        // A page that could not be re-read for another reason than the transport is not shown any longer.
        val refused = failures.filterValues { !transientFailure(it) }
        if (proof.sameAuthority(next)) {
            proof.extend(next)
            if (P2Capability.OVERVIEW in refused) clearProductInvite()
            productViews = productViews - refused.keys
            watchGaps = watchGaps.forgetPages(refused.keys)
            for ((action, failure) in failures) {
                val gap = readGap(failure) ?: continue
                watchGaps = watchGaps.interrupt(action, productViews[action], gap)
            }
            renewedPages = RenewedPages(pages, startingGaps)
        } else {
            val watched = watchedTopic
            storedOutcome = null
            storedQueryFailed = false
            stopWatching()
            clearProductInvite()
            discardProductDraft()
            clearStrictPresentation()
            strictOperation = submittedStrictOperation()
            productAuthority = next
            watchGaps = ProductWatchGaps()
            productViews = pages
            renewedPages = null
            recoveryPresentation = recoveryPresentation.authorityChanged()
            draftNotice = getString(R.string.wf_host_scope_replaced)
            // An open watch restarts so that its reads run under the new grants.
            watched?.let { (action, target) -> watchTyped(action, target) }
        }
        refused.values.firstOrNull()?.let { status = getString(R.string.wf_host_renew_declined, failureText(it)) }
    }

    private fun replacePages(batch: RenewedPages) {
        if (productAuthority == null) return
        productViews = renewedViews(productViews, batch.pages)
        watchGaps = watchGaps.refreshed(batch.pages, productAuthority, SystemClock.elapsedRealtime(), batch.startingGaps)
        recheckDrafts()
    }

    // A draft moves to the re-read page only while the object it was made on is unchanged.
    private fun recheckDrafts() {
        strictOperation?.let { operation ->
            if (operation.trialRead?.holdsOn(productViews[P2Capability.STRICT]) == false) {
                strictOperation = operation.copy(trialRead = null)
            }
        }
        val anchor = productPlanSource
        val target = productPlanTarget
        if (anchor != null && target != null) {
            val fresh = productViews[anchor.action]
            if (sameDraftObject(anchor, fresh, target)) {
                productPlanSource = fresh
            } else if (maintenanceState.ref == null) {
                discardProductDraft()
                draftNotice = getString(R.string.wf_host_draft_changed)
            } else if (productPlanKeepsPause &&
                maintenanceState.trial?.pausedCheck?.let { pausedEvidenceHolds(it, fresh) } == false) {
                maintenanceState = maintenanceState.copy(trial = null, label = getString(R.string.wf_host_paused_check_changed))
                draftNotice = maintenanceState.label
            }
        }
        val options = strictCatalog ?: return
        if (strictChoiceHolds(strictAnchor, productViews[P2Capability.STRICT], options)) {
            strictAnchor = productViews[P2Capability.STRICT]
            return
        }
        val submitted = strictOperation?.let { it.trialRequested || it.receipt != null } == true
        productImpactSheet = false
        strictAnchor = null
        strictCatalog = null
        strictImpact = null
        strictNotice = ""
        strictTarget = null
        if (!submitted) {
            strictOperation = null
            strictWriteOpen = false
            strictWriteNotice = ""
            draftNotice = getString(R.string.wf_host_choice_changed)
        }
    }

    private fun renewalFailed(session: ProductSession, failure: Throwable) {
        renewalFailure = getString(R.string.wf_host_renew_failure, failureText(failure))
        // Transport trouble leaves the current proof; the timer tries again until it runs out.
        if (transientFailure(failure)) {
            renewalGap = readGap(failure)
            for ((action, page) in productViews) {
                watchGaps = watchGaps.interrupt(action, page, requireNotNull(renewalGap))
            }
            return
        }
        noteRefusal(session, failure)
        stopWatching()
        forgetProductAuthority()
        panel = P0StatusPanel(P0ReadPhase.RECHECK)
        status = renewalFailure
    }

    private fun recheckProductAuthority(
        recoveryCheck: Boolean = false, verifyViewer: InviteResult.Confirmed? = null, loadHome: Boolean = false,
    ) {
        if (productLocked || busy || watching || background) return
        val session = Runtime.session ?: return
        if (session.signInRequired) return
        if (runCatching { input() }.getOrNull() != session.binding || client.trim() != session.clientId) {
            bindingChanged()
            return
        }
        val recoveryTicket = if (recoveryCheck) {
            val next = recoveryPresentation.beginManualCheck() ?: return
            recoveryPresentation = next
            next.flow.serial
        } else null
        val epoch = Runtime.epoch.get()
        val foreground = foregroundEpoch.get()
        val checkPairing = session.awaitingApprovalUntil?.isAfter(Instant.now()) == true
        val checkPhones = verifyViewer != null || productInvite != null
        fun current() = !background && foregroundEpoch.get() == foreground &&
            Runtime.epoch.get() == epoch && Runtime.session === session
        foregroundRead.cancel()
        busy = true
        status = getString(R.string.wf_host_verify_authority)
        Runtime.io.execute {
            if (!current()) { show(epoch) {}; return@execute }
            try {
                val verified = environment.reader(session, credentials, ::current, snapshots)
                    .recheck(checkPhones, checkPairing || loadHome)
                val proof = verified.authority
                val home = verified.pages
                show(epoch) {
                    if (!current() || session.signInRequired || !proof.valid(SystemClock.elapsedRealtime())) return@show
                    // A handshake does not re-authorize individual cached rows.
                    discardProductDraft()
                    storedOutcome = null
                    storedQueryFailed = false
                    productViews = home
                    clearStrictPresentation()
                    strictOperation = submittedStrictOperation()
                    productAuthority = proof
                    watchGaps = ProductWatchGaps()
                    renewedPages = null
                    renewalFailure = ""
                    renewalGap = null
                    draftNotice = null
                    refusal = null
                    // The router accepted this phone, so this connection replaces any saved one.
                    keepConnection(session)
                    recoveryPresentation = if (recoveryTicket != null)
                        recoveryPresentation.manualResult(recoveryTicket, proof, session.recoveryPresentationIdentity,
                            SystemClock.elapsedRealtime())
                    else recoveryPresentation.authorityChanged()
                    session.awaitingApprovalUntil = null
                    pairReceipt = null
                    closeProductPairSheet()
                    openSetupFirst = false
                    panel = if (home.isEmpty()) P0StatusPanel.ready() else P0StatusPanel(P0ReadPhase.READ_COMPLETE)
                    val account = home[P2Capability.OVERVIEW]
                    val offer = productInvite
                    if (offer != null && (account == null || !offer.allowed(session.recoveryPresentationIdentity,
                            proof.grants, account, Instant.now(), SystemClock.elapsedRealtime()))) clearProductInvite()
                    status = when {
                        verifyViewer?.matches(account) == true ->
                            getString(R.string.wf_host_new_phone_checked)
                        verifyViewer != null -> getString(R.string.wf_host_new_phone_pending)
                        productInvite != null -> getString(R.string.wf_host_invite_admin_checked)
                        offer != null -> getString(R.string.wf_host_invite_admin_missing)
                        home.isEmpty() -> getString(R.string.wf_host_device_checked)
                        else -> getString(R.string.wf_host_home_checked)
                    }
                }
            } catch (failure: Exception) {
                show(epoch) {
                    if (!current()) return@show
                    refusal = null
                    noteRefusal(session, failure)
                    forgetProductAuthority()
                    if (recoveryTicket != null) recoveryFlow =
                        recoveryFlow.checked(recoveryTicket, null, SystemClock.elapsedRealtime())
                    panel = P0StatusPanel(P0ReadPhase.RECHECK)
                    status = getString(when {
                        checkPairing -> R.string.wf_host_pair_approval_required
                        checkPhones -> R.string.wf_host_phone_access_check
                        else -> R.string.wf_host_authority_unknown
                    }, failureText(failure))

                }
            }
        }
    }

    private fun openProductSetup(forRecovery: Boolean) {
        setupForRecovery=forRecovery
        openSetupFirst=true
        productWelcome=false
        productGuideRequested=false
    }

    private fun returnToProductGuide() {
        if (productLocked || loggedIn || busy) return
        // Leave the interrupted browser flow, not the user's saved connection.
        Runtime.invalidateLoginForEdit()
        syncLogin()
        Runtime.pairing.clear()
        closeProductPairSheet()
        status = getString(R.string.wf_host_login_stopped)
        openSetupFirst=false
        productWelcome=true
        productGuideRequested=true
    }

    private fun openProductPairSheet() {
        if (busy) return
        productCaptureIssue = null
        productPairSheet = true
    }

    private fun closeProductPairSheet() {
        productPairReadGeneration++
        qrScan.cancel()
        setupOwner.capture = null
        productPairSheet = false
        productCaptureIssue = null
        scannedQr = null
    }

    private fun connectionRules() = ConnectionRules(
        signedIn = loggedIn, authorized = loggedIn && productAuthority != null,
        pending = Runtime.session?.awaitingApprovalUntil?.isAfter(Instant.now()) == true,
        busy = busy, canLock = deviceState.canConfirm,
        refreshable = canRefresh, profileChanged = panel.connection == P0ReadPhase.CONFIG_CHANGED,
        sessionExpired = Runtime.session?.signInRequired == true,
        needsUnbind = needsUnbind,
        persisted = persistedBinding, protectedStorage = protectedLocalStorage,
        capture = productPairSheet,
    )

    private fun connectionDisplay() = ConnectionDisplay(
        connectionRules(), domain, issuer, router, pin, client, phoneAlias,
        recoverySetup = setupForRecovery, importedUntil = currentImportedDeadline(), awaiting = pairReceipt != null,
        sheet = pairSheetState,
        issue = productCaptureIssue, report = diagnosticDisplay, canFocus = foregroundVisible && !productLocked,
    )

    private fun entryScope() = ProductEntryScope(reads.presentationKey,
        Runtime.session?.recoveryPresentationIdentity, foregroundEpoch.get())

    private fun scopeActive(scope: ProductEntryScope) = scope.current(
        reads.presentationKey, Runtime.session?.recoveryPresentationIdentity, foregroundEpoch.get(),
        foregroundVisible && !background && !productLocked && !isFinishing && !isDestroyed,
    )

    private fun connectionEvents(): ConnectionEvents {
        val scope = entryScope()
        val sheet = pairSheetState
        val attempt = productPairReadGeneration
        fun current() = scopeActive(scope) && setup.step == null
        return ConnectionEvents(
            send = { action ->
                workspace.dispatch(action, connectionRules(), current(), ::dispatchConnection)
            },
            edit = { field, value ->
                workspace.edit(field, value, connectionRules(), current(), ::changeField)
            },
            pair = { intent ->
                if (current() && productPairSheet && !busy && attempt == productPairReadGeneration &&
                    sheet != null && pairSheetState === sheet) dispatchPair(intent)
            },
        )
    }

    private fun changeField(field: ConnectionField, value: String) {
        when (field) {
            ConnectionField.DOMAIN -> domain = value
            ConnectionField.ISSUER -> issuer = value
            ConnectionField.ROUTER -> router = value
            ConnectionField.PIN -> pin = value
            ConnectionField.CLIENT -> client = value
            ConnectionField.ALIAS -> { phoneAlias = value.take(80); return }
            ConnectionField.INVITATION -> {
                invitation = value
                return
            }
        }
        bindingChanged()
    }

    private fun dispatchConnection(action: ConnectionIntent) {
        when (action) {
            ConnectionIntent.GUIDE -> returnToProductGuide()
            ConnectionIntent.LOGIN -> openLogin()
            ConnectionIntent.LOCK -> lockProduct()
            ConnectionIntent.VERIFY -> recheckProductAuthority(loadHome = true)
            ConnectionIntent.RENEW -> renew()
            ConnectionIntent.COPY_PUBLIC -> copyPublic()
            ConnectionIntent.SIGN_OUT -> signOut()
            ConnectionIntent.RESET -> clear(forgetConnection = false)
            ConnectionIntent.UNBIND -> unbind()
            ConnectionIntent.SAVE -> saveBinding()
            ConnectionIntent.RESTORE -> restoreBinding()
            ConnectionIntent.SCAN -> {
                openProductPairSheet()
                if (pairReceipt == null && scannedQr == null && !connectionRules().pending) qrScan.start()
            }
            ConnectionIntent.CAMERA -> {
                productCaptureIssue = null
                qrScan.start()
            }
            ConnectionIntent.PHOTO -> pickProductPairPhoto()
            ConnectionIntent.SETTINGS -> productCaptureIssue = openProductCameraSettings(this)
            ConnectionIntent.MANUAL -> {
                invitation = ""
                Runtime.pairing.clear()
                closeProductPairSheet()
                openProductSetup(false)
            }
            ConnectionIntent.CLOSE_SCAN -> closeProductPairSheet()
            ConnectionIntent.SUBMIT -> try { sendPair() } finally { invitation = "" }
            ConnectionIntent.PREVIEW_REPORT -> {
                diagnosticExport.showPreview(diagnosticJson(BuildConfig.VERSION_NAME, panel, Instant.now()), diagnosticSessionSignal())
                refreshDiagnosticDisplay()
            }
            ConnectionIntent.SAVE_REPORT -> saveDiagnostic()
            ConnectionIntent.CLOSE_REPORT -> {
                diagnosticExport.closePreview()
                refreshDiagnosticDisplay()
            }
        }
    }

    private fun dispatchPair(intent: WfPairIntent) {
        when (intent) {
            WfPairIntent.BEGIN_SCAN -> {
                if (pairReceipt?.expiresAt?.isAfter(Instant.now()) == false) pairReceipt = null
                if (pairReceipt == null) {
                    scannedQr = null
                    productCaptureIssue = null
                    qrScan.start()
                }
            }
            WfPairIntent.CONFIRM_IDENTITY -> scannedQr?.let(::acceptQr)
            WfPairIntent.DISCARD_SCAN -> { scannedQr = null; productCaptureIssue = null }
            WfPairIntent.CHECK_APPROVAL -> {
                if (pairReceipt?.expiresAt?.isAfter(Instant.now()) == true) recheckProductAuthority()
            }
            WfPairIntent.CAMERA_SETTINGS -> productCaptureIssue = openProductCameraSettings(this)
            WfPairIntent.RETURN_TO_WELCOME -> closeProductPairSheet()
        }
    }

    private fun pickProductPairPhoto() {
        if (!productPairSheet || busy || background || productLocked || setupOwner.capture != null) return
        productCaptureIssue = null
        setupOwner.capture = SetupCapture.PHOTO
        try {
            photoQr.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly))
        } catch (_: Exception) {
            setupOwner.capture = null
            productCaptureIssue = ProductCaptureIssue.PHOTO_UNAVAILABLE
        }
    }

    private fun consumeCapture(kind: SetupCapture): Boolean {
        if (setupOwner.capture != kind) return false
        setupOwner.capture = null
        return !productLocked && !needsUnbind && setup.step == null
    }

    private fun beginTrustedSetup(locator: SetupLocator) {
        if (productLocked || needsUnbind || background || setup.step != null) return
        if (Runtime.session?.awaitingApprovalUntil?.isAfter(Instant.now()) == true) {
            productCaptureIssue = ProductCaptureIssue.PENDING
            return
        }
        closeProductPairSheet()
        stopWatching()
        forgetProductAuthority()
        if (Runtime.pending != null) Runtime.invalidateLoginForEdit()
        Runtime.pairing.clear()
        invitation = ""
        phoneAlias = ""
        setup.begin(locator, productSetupOwner(bindingVault, getString(R.string.wf_setup_phone_name)))
    }

    private fun setupDisplay(): SetupDisplay? {
        val shown = setupOwner.presentation ?: return null
        if (productLocked || needsUnbind) return null
        val owner = entryScope()
        return SetupDisplay(shown, protectedLocalStorage, deviceState.canConfirm) { event ->
            if (!scopeActive(owner) || shown !== setup.step || needsUnbind ||
                event is SetupAction.Bind && event.maintain && !LocalDeviceConfirmation.available(this)) {
                if (event is SetupAction.Verify) event.secret.fill(0)
            } else {
                setup.send(shown, event)
                if (setup.step == null) {
                    if (loggedIn) recheckProductAuthority(loadHome = true)
                    else if (!persistedBinding) {
                        productWelcome = true
                        openSetupFirst = false
                        productGuideRequested = false
                    }
                }
            }
        }
    }

    private fun observeSetup() {
        lifecycleScope.launch {
            repeatOnLifecycle(Lifecycle.State.RESUMED) {
                if (productLocked || needsUnbind) setup.exit() else setup.resume()
                setup.effects.collect { command ->
                    if (command == null || background || productLocked || needsUnbind ||
                        isFinishing || isDestroyed || !setup.take(command)) return@collect
                    when (command) {
                        is SetupEffect.Browse -> try {
                            startActivity(Intent(Intent.ACTION_VIEW, command.uri.toASCIIString().toUri())
                                .addCategory(Intent.CATEGORY_BROWSABLE))
                        } catch (_: Exception) {
                            setup.noBrowser()
                        }
                        is SetupEffect.Check -> enterBoundPhone(command)
                    }
                }
            }
        }
    }

    /** Only after the signed device check. The home read validates the live grant before replacing the vault. */
    private fun enterBoundPhone(command: SetupEffect.Check) {
        val source = command.request
        clear(forgetConnection = false)
        val session = ProductSession(source.binding, command.grant, source.metadata, source.clientId,
            Runtime.savedConnections.begin(), mayKeepLogin = true)
        Runtime.installSession(Runtime.epoch.get(), session)
        showBinding(source.binding, source.clientId)
        openSetupFirst = false
        setupForRecovery = false
        productWelcome = false
        productGuideRequested = false
        syncLogin()
        recheckProductAuthority(loadHome = true)
    }

    private fun oldPhoneIdentity(): String? {
        val session = Runtime.session ?: return null
        val proof = productAuthority ?: return null
        if (background || productLocked || renewalPending || session.signInRequired ||
            !proof.valid(SystemClock.elapsedRealtime())) return null
        return reads.fingerprint?.takeIf(fullDeviceId::matches)
    }

    private fun recoveryDisplay(): RecoveryDisplay? {
        val session = Runtime.session ?: return null
        if (background || productLocked || !loggedIn) return null
        return RecoveryDisplay(recoveryFlow, busy, p4Pending, p4Reply, p4Factor,
            oldPhoneIdentity(), session.binding, session.recoveryPresentationIdentity)
    }

    private fun recoveryEvents(): RecoveryEvents {
        val scope = entryScope()
        val shownFlow = recoveryFlow.serial
        val shownForm = p4FormGeneration
        fun current() = scopeActive(scope) && recoveryFlow.serial == shownFlow && p4FormGeneration == shownForm
        return RecoveryEvents(
            select = { if (current() && (it != RecoveryRole.OLD_PHONE || oldPhoneIdentity() != null)) selectRecoveryRole(it) },
            leave = { if (current()) leaveRecoveryForm() },
            tick = { if (current()) tickProductRecovery() },
            begin = { previous, alias -> if (current()) beginReplacement(previous, alias) },
            replace = { if (current()) approveReplacement(it) },
            recheck = { if (current()) recheckProductAuthority(recoveryCheck = true) },
            recover = { mode, code, alias, factor -> if (current()) performRecovery(mode, code, alias, factor) },
            send = { shown, value ->
                receiveRecoveryFactor(shown, p4Factor, p4FactorWait, busy && current(), Instant.now(), value)
            },
            cancel = { shown ->
                if (current() && cancelIndependentFactor(shown, p4Factor, p4FactorWait)) {
                    recoveryFlow = recoveryFlow.stopWaiting()
                    p4Factor = null
                    p4Reply = null
                }
            },
            dismiss = { if (current()) { p4Pending = null; p4Reply = null } },
        )
    }

    private fun diagnosticSessionSignal(): DiagnosticSessionSignal =
        DiagnosticSessionSignal(Runtime.epoch.get(), Runtime.session != null)

    private fun refreshDiagnosticDisplay() {
        diagnosticDisplay = diagnosticExport.display()
    }

    private fun invalidateDiagnostic() {
        diagnosticExport.invalidate()
        refreshDiagnosticDisplay()
    }

    private fun bindingChanged() {
        invalidateDiagnostic()
        var hadLogin = loggedIn
        // Keep saved connections, but revoke old in-memory login work and device proof.
        hadLogin = Runtime.invalidateLoginForEdit() || hadLogin
        syncLogin()
        foregroundEpoch.incrementAndGet()
        snapshots.cancel()
        forgetProductAuthority()
        strictOperation = null
        clearP4Presentation()
        Runtime.pairing.clear()
        scannedQr=null
        stopWatching()
        maintenanceState = P3ConnectedState()
        invitation = ""
        pairReceipt = null
        if (hadLogin) {
            panel=P0StatusPanel(P0ReadPhase.CONFIG_CHANGED)
            status=getString(R.string.wf_host_profile_changed)
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        process(intent)
    }

    private fun emptyConnectionForm() = domain.isEmpty() && issuer.isEmpty() && router.isEmpty() &&
        pin.isEmpty() && client.isEmpty()

    /** A new proof must belong to this foreground and this login. Never take over a setup or approval. */
    private fun foregroundReadOwner(attachRestored: Boolean = false): ProductIdentityScope? {
        if (background || isDestroyed || isFinishing || productLocked || needsUnbind ||
            !defaultPath.canAttemptRead || refusal != null || productAuthority != null || Runtime.pending != null ||
            setup.step != null || productPairSheet || openSetupFirst || recoveryFlow.role != RecoveryRole.NONE ||
            operationPrompt != null || maintenancePrompt != null || currentImportedDeadline() != null) return null
        val session = Runtime.session
        if (session == null) {
            if (!reopenSaved(persistedBinding, false, false, connectionPrefs.getBoolean("signedOut", false),
                    productLocked, Runtime.reopened)) return null
        } else {
            if (session.signInRequired || session.awaitingApprovalUntil != null) return null
            // A rotation can destroy the Activity that started the single-use token refresh.
            // Rejoin its result, never rotate again or overwrite a form the user has started.
            if (attachRestored && !busy && persistedBinding && emptyConnectionForm() &&
                session.restoredFor(Runtime.epoch.get()) && !connectionPrefs.getBoolean("signedOut", false)) {
                showBinding(session.binding, session.clientId)
                syncLogin()
            }
            if (runCatching { input() }.getOrNull() != session.binding || client.trim() != session.clientId) return null
        }
        return ProductIdentityScope(session?.recoveryPresentationIdentity ?: savedOwner, reads.presentationKey,
            Runtime.epoch.get(), foregroundEpoch.get())
    }

    private fun requestForegroundRead() {
        val owner = foregroundReadOwner(attachRestored = true) ?: return
        foregroundRead.request(owner)
        // Let activity results and the current completion release the worker first.
        window.decorView.post { resumeForegroundRead() }
    }

    private fun resumeForegroundRead() {
        if (!foregroundRead.pending || !foregroundRead.take(foregroundReadOwner(), busy || watching)) return
        if (Runtime.session == null) {
            Runtime.reopened = true
            restoreBinding()
        } else recheckProductAuthority(loadHome = true)
    }

    override fun onStart() {
        super.onStart()
        background=false
        foregroundVisible = true
        protectedLocalStorage = bindingVault.isReady()
        refreshDevicePresentation()
        syncLogin()
        defaultPath.start()
        Runtime.session?.takeIf { !productLocked && !it.signInRequired && it.token.refresh != null }
            ?.let { refreshInBackground(it, it.token) }
        if (setup.step == null) {
            if (Runtime.session?.awaitingApprovalUntil?.isAfter(Instant.now()) == true) recheckProductAuthority()
            else requestForegroundRead()
        }
    }
    private fun pairingOwner(): Any? = Runtime.session?.recoveryPresentationIdentity

    private fun restrictPairingToBrowser() {
        Runtime.pairing.leaveForeground(Runtime.pending, runCatching { input() }.getOrNull(), client.trim(),
            productLocked, Runtime.session != null)
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (!hasFocus) restrictPairingToBrowser() else checkBrowserReturn()
    }

    override fun onResume() {
        super.onResume()
        qrScan.resume()
        checkBrowserReturn()
    }

    private fun checkBrowserReturn() {
        if (Runtime.pairing.returnedWithoutCallback())
            status = getString(R.string.wf_host_pair_browser_return)
    }

    override fun onPause() {
        setup.pause()
        restrictPairingToBrowser()
        leaveProductRecovery()
        super.onPause()
    }
    override fun onStop() {
        background=true
        foregroundVisible = false
        if (!isChangingConfigurations && qrScan.request != null) closeProductPairSheet()
        defaultPath.stop(keepBrowserPath = setup.awaitingBrowser)
        setup.stopped(isChangingConfigurations, productLocked ||
            getSystemService(android.app.KeyguardManager::class.java)?.isDeviceLocked == true)
        restrictPairingToBrowser()
        interruptRemotePresentation(leavingForBrowser = true)
        if (Runtime.session!=null) status=getString(R.string.wf_host_read_paused)
        super.onStop()
    }

    private fun changedDefaultPath(nowAvailable:Boolean) {
        if (background || isDestroyed || isFinishing) return
        Runtime.http.connectionPool.evictAll()
        setup.changedNetwork()
        if (Runtime.session == null) {
            Runtime.pairing.clear()
            if (nowAvailable) requestForegroundRead()
            return
        }
        interruptRemotePresentation()
        status = when {
            maintenanceState.ref != null -> getString(R.string.wf_host_switched_during_operation)
            !nowAvailable -> getString(R.string.wf_host_offline)
            else -> getString(R.string.wf_host_network_changed)
        }
        if (nowAvailable) requestForegroundRead()
    }

    private fun interruptRemotePresentation(leavingForBrowser: Boolean = false) {
        foregroundRead.cancel()
        foregroundEpoch.incrementAndGet()
        forgetProductAuthority()
        cancelOperationPrompt()
        clearP4Presentation()
        scannedQr=null
        if (!leavingForBrowser) Runtime.pairing.clear()
        stopWatching()
        maintenanceState = maintenanceState.interrupted()
        invitation = ""
        if (pairReceipt != null) closeProductPairSheet()
        pairReceipt = null
        snapshots.cancel()
        panel=P0StatusPanel(if (Runtime.session==null) P0ReadPhase.NO_SESSION else P0ReadPhase.READ_AGAIN)
    }

    private fun syncLogin() {
        loggedIn=Runtime.session!=null
        canRefresh=Runtime.session?.let { !it.signInRequired && it.token.refresh != null } == true
        diagnosticExport.observeSession(diagnosticSessionSignal())
        refreshDiagnosticDisplay()
    }

    private fun input(): Binding = Binding(URI(domain.trim()),URI(issuer.trim()),router.trim(),pin.trim().lowercase())
    private fun showBinding(binding:Binding,id:String) {
        domain=binding.origin.toString();issuer=binding.issuer.toString()
        router=binding.routerId;pin=binding.pin;client=id
    }

    private fun openLogin() {
        if (productLocked || needsUnbind) return
        leaveProductRecovery()
        stopWatching()
        forgetProductAuthority()
        refusal=null
        val bound=try { input() } catch (_:Exception) {
            Runtime.pairing.clear()
            status=getString(R.string.wf_host_verify_binding)
            return
        }
        if (Runtime.session != null || Runtime.pending != null) Runtime.pairing.clear()
        val id=client.trim()
        val ticket=Runtime.epoch.incrementAndGet()
        // A saved connection stays until a new one is confirmed.
        Runtime.session=null
        Runtime.pending=null
        snapshots.cancel()
        panel=P0StatusPanel()
        syncLogin()
        busy=true
        status=getString(R.string.wf_host_oauth_check)
        Runtime.io.execute {
            try {
                val p=Runtime.oauth.start(bound,id)
                show(ticket) {
                    if (background || productLocked) {
                        Runtime.pairing.clear()
                        return@show
                    }
                    Runtime.pending=p
                    try {
                        startActivity(Intent(Intent.ACTION_VIEW,p.browser.toString().toUri()).addCategory(Intent.CATEGORY_BROWSABLE))
                        Runtime.pairing.browserStarted(p)
                        status=getString(R.string.wf_host_login_browser)
                    } catch (_: Exception) {
                        Runtime.pending=null
                        Runtime.pairing.clear()
                        status=getString(R.string.wf_host_browser_unavailable)
                    }
                }
            } catch (failure: Exception) {
                show(ticket) {
                    Runtime.pairing.clear()
                    if (!background) status = if (failure is LoginFailure) failureText(failure)
                        else getString(R.string.wf_host_login_init_failure)
                }
            }
        }
    }

    private fun process(i: Intent?) {
        if (i?.action!=Intent.ACTION_VIEW) return
        if (productLocked) {
            setIntent(Intent(Intent.ACTION_MAIN))
            return
        }
        val data=i.dataString ?: return
        setIntent(Intent(Intent.ACTION_MAIN))
        if (setup.step != null) {
            setup.callback(data)
            return
        }
        val p=Runtime.pending ?: run {
            // Explicit intents may bypass the Manifest filter; do not read the callback query.
            if (!runCatching { matchesAppCallbackAddress(URI(data)) }.getOrDefault(false)) return
            // Read only local state. A browser return cannot restore a lost pending login.
            val surface = productMissingBrowserLoginSurface(Runtime.session != null,
                persistedBinding || runCatching { input() }.isSuccess)
            if (surface != null) {
                openSetupFirst = surface == ProductBindingSurface.FORM
                productGuideRequested = surface == ProductBindingSurface.GUIDE
                productWelcome = productGuideRequested
                status = getString(R.string.wf_failure_restart_browser)
            }
            return
        }
        if (productPendingLoginDraft(p, Instant.now())
                ?.matches(runCatching { input() }.getOrNull(), client.trim()) != true) {
            Runtime.pending = null
            Runtime.pairing.clear()
            status = getString(R.string.wf_host_profile_changed)
            return
        }
        val uri = try { URI(data) } catch (_: Exception) {
            Runtime.pairing.failed(p)
            status = getString(R.string.wf_host_callback_invalid)
            return
        }
        try { callbackCode(p, uri, Instant.now()) } catch (e: LoginFailure) {
            Runtime.pairing.failed(p)
            status = failureText(e)
            return
        }
        Runtime.pairing.acceptingCallback(p)
        Runtime.pending=null
        val ticket=Runtime.epoch.get()
        busy=true
        status=getString(R.string.wf_host_redeeming)
        val storage = Runtime.savedConnections.begin()
        Runtime.io.execute {
            try {
                val grant=Runtime.oauth.redeem(p,uri)
                val keep=bindingVault.keepLogin(Runtime.keys, p.binding)
                val session=ProductSession(p.binding,grant,p.metadata,p.clientId,storage,keep)
                Runtime.installSession(ticket, session)
                show(ticket) {
                    if (background || productLocked || Runtime.session !== session) Runtime.pairing.failed(p)
                    else Runtime.pairing.authenticated(p, session.recoveryPresentationIdentity)
                    if (keep) setSignedOut(false)
                    if (keep) keepConnection(session)
                    showBinding(p.binding,p.clientId)
                    panel=P0StatusPanel.ready()
                    status=getString(R.string.wf_host_logged_in)
                    if (keep && persistedBinding && !setupForRecovery &&
                        !background && !productLocked && currentImportedDeadline() == null && Runtime.session === session) {
                        openSetupFirst = false
                        requestForegroundRead()
                    }
                }
            } catch (failure: Exception) {
                show(ticket) {
                    Runtime.pairing.failed(p)
                    if (!background) status = if (failure is LoginFailure) failureText(failure) else getString(R.string.wf_host_redeem_failure)
                }
            }
        }
    }

    private fun renew() {
        leaveProductRecovery()
        val session=Runtime.session ?: return
        if (busy) return
        // The watch holds the io thread until it is stopped.
        stopWatching()
        val ticket=Runtime.epoch.get()
        busy=true
        status=getString(R.string.wf_host_refreshing_access)
        Runtime.io.execute {
            try {
                credentials.renewToken(session)
                show(ticket) {
                    if (Runtime.session === session && !session.signInRequired)
                        status=getString(R.string.wf_host_access_renewed)
                }
            } catch (e: LoginFailure) {
                show(ticket) { status=failureText(e) }
            } catch (_:Exception) {
                show(ticket) { status=getString(R.string.wf_host_refresh_failure) }
            }
        }
    }

    private fun saveBinding(){
        val session=Runtime.session ?: return
        if (session.token.refresh == null) return
        if(busy || runCatching{input()}.getOrNull()!=session.binding || client.trim()!=session.clientId) return
        if(!bindingVault.isReady()){protectedLocalStorage=false;status=getString(R.string.wf_host_save_security_required);return}
        keepConnection(session, manual = true)
    }

    private fun keepConnection(session: ProductSession, manual: Boolean = false) {
        if (session.token.refresh == null || Runtime.session !== session ||
            session.signInRequired) return
        val save = session.storage.request(manual) ?: return
        val epoch = Runtime.epoch.get()
        fun current() = Runtime.epoch.get() == epoch && Runtime.session === session && !session.signInRequired
        if (manual) {
            stopWatching()
            busy = true
        }
        val worker = if (manual) Runtime.io else Runtime.renewal
        worker.execute {
            val stored = runCatching {
                synchronized(session) {
                    save.write(::current) { wanted -> credentials.storeCurrentToken(session, wanted) }
                }
            }.getOrDefault(false)
            runOnUiThread {
                // The visible Activity may have been recreated since the save was requested.
                if (current()) {
                    persistedBinding = bindingVault.hasSaved()
                    if (stored) setSignedOut(false)
                }
                if (manual) show(epoch) {
                    if (current() && session.storage.saved && stored && persistedBinding)
                        status = getString(R.string.wf_host_profile_saved)
                    else if (current() && !stored) status = getString(R.string.wf_host_profile_save_failure)
                }
            }
        }
    }
    private fun setSignedOut(value: Boolean) = connectionPrefs.edit { putBoolean("signedOut", value) }
    // Keeps the saved connection and this phone's key. A later start waits for a tap before using them.
    private fun signOut() {
        if (busy) return
        setSignedOut(true)
        clear(forgetConnection = false)
    }
    private fun unbind() {
        if (busy) return
        val keyDeleted = forgetPhone()
        productWelcome = !needsUnbind
        if (needsUnbind) openProductSetup(false)
        status = if (keyDeleted) getString(R.string.wf_host_unbound) else getString(R.string.wf_host_unbound_key_failed)
    }
    // Deletes the saved connection, the trial receipt and this phone's key; the router needs a new pairing.
    private fun forgetPhone(): Boolean {
        clear(forgetConnection = true)
        setSignedOut(false)
        domain = ""; issuer = ""; router = ""; pin = ""; client = ""
        openSetupFirst = false
        productGuideRequested = false
        productWelcome = false
        val deleted = runCatching { Runtime.keys.delete() }.isSuccess
        if (deleted && needsUnbind) {
            needsUnbind = false
            connectionPrefs.edit { remove("needsUnbind") }
        }
        return deleted
    }
    // Losing remote authority ends all live work. Only explicit local unbinding deletes the handset key.
    private fun retireLogin(session: ProductSession, kind: FailureKind) {
        if (Runtime.session !== session) return
        val disposition = session.retire(kind)
        frozenLoginOwnsConnection = kind == FailureKind.FROZEN && disposition == ConnectionAfterRefusal.WAIT_FOR_USER
        if (disposition != ConnectionAfterRefusal.KEEP_OTHER) {
            needsUnbind = disposition == ConnectionAfterRefusal.REQUIRE_UNBIND
            connectionPrefs.edit {
                putBoolean("signedOut", true)
                putBoolean("needsUnbind", needsUnbind)
            }
        }
        if (kind == FailureKind.REVOKED) {
            if (needsUnbind) {
                Runtime.savedConnections.delete { bindingVault.clear() }
                persistedBinding = false
            }
            // A receipt may predate a change of router. Never delete it on profile ownership alone.
            val binding = session.binding
            val strict = strictReceiptVault
            val maintenance = maintenanceVault
            Runtime.io.execute {
                strict.clearFor(Runtime.keys, binding)
                maintenance.clearFor(Runtime.keys, binding)
            }
            domain = ""; issuer = ""; router = ""; pin = ""; client = ""
            productWelcome = false
            productGuideRequested = false
        }
        clear(forgetConnection = false)
        refusal = kind
    }

    private fun noteRefusal(session: ProductSession, failure: Throwable?) {
        if (Runtime.session !== session) return
        val kind = (failure as? LoginFailure)?.kind ?: return
        if (kind == FailureKind.REVOKED || kind == FailureKind.FROZEN || signInNeeded(failure)) {
            retireLogin(session, kind)
            return
        }
        if (kind != FailureKind.APPROVAL_REQUIRED) return
        Runtime.pairing.clear()
        refusal = kind
    }
    private fun restoreBinding(){
        if(busy || !persistedBinding || Runtime.session!=null || needsUnbind)return
        if(!bindingVault.isReady()){protectedLocalStorage=false;status=getString(R.string.wf_host_restore_security_required);return}
        val e=Runtime.epoch.incrementAndGet()
        val storage = Runtime.savedConnections.begin(restored = true)
        busy=true
        status=getString(R.string.wf_host_restoring_profile)
        Runtime.io.execute {
            var saved:SavedRemoteBinding?=null
            try {
                // The saved connection is only replaced by a confirmed successor, never dropped on failure.
                val profile = bindingVault.read(Runtime.keys) ?: throw LoginFailure(FailureLabel.SAVED_CONNECTION)
                if (!storage.saved) return@execute
                saved=profile
                val renewed=Runtime.oauth.refreshSaved(profile)
                val session=ProductSession(profile.binding,renewed,profile.metadata,profile.client,storage,
                    mayKeepLogin=true, restoredAt=e)
                synchronized(Runtime) {
                    if(Runtime.epoch.get()!=e || !storage.saved)return@execute
                    Runtime.session=session
                }
                synchronized(session) { credentials.rememberRotatedToken(session) }
                show(e) {
                    if (!storage.saved) return@show
                    showBinding(profile.binding,profile.client)
                    persistedBinding=bindingVault.hasSaved()
                    setSignedOut(false)
                    refusal=null
                    panel=P0StatusPanel.ready()
                    status=getString(R.string.wf_host_local_identity_checked)
                    // Go on to the device check, which opens the home page for an approved phone.
                    if (Runtime.session === session) {
                        openSetupFirst = false
                        requestForegroundRead()
                    }
                }
            }catch(failure:LoginFailure){
                show(e){
                    if (!storage.saved) return@show
                    persistedBinding=bindingVault.hasSaved()
                    saved?.let { showBinding(it.binding,it.client) }
                    if(signInNeeded(failure)) {
                        setSignedOut(true)
                        openSetupFirst=true
                        refusal=FailureKind.ACCESS_REJECTED
                    }
                    status = getString(if (signInNeeded(failure)) R.string.wf_host_restore_sign_in
                        else R.string.wf_host_restore_retry, failureText(failure))

                }
            }
            catch(_:Exception){show(e){if(storage.saved) {
                persistedBinding=bindingVault.hasSaved()
                status=getString(R.string.wf_host_restore_unverified)
            }}}
        }
    }

    private fun selectRecoveryRole(role: RecoveryRole) {
        if (busy || background || productLocked ||
            role == RecoveryRole.OLD_PHONE && oldPhoneIdentity() == null) return
        p4Pending = null
        p4Reply = null
        p4Factor = null
        recoveryPresentation = recoveryPresentation.copy(flow = recoveryFlow.select(role), notice = null)
    }

    private fun tickProductRecovery() {
        val next = recoveryFlow.tick(Instant.now(), SystemClock.elapsedRealtime())
        if (next != recoveryFlow) {
            recoveryFlow = next
            if (next.phase == RecoveryPhase.EXPIRED) p4Pending = null
        }
    }

    private fun leaveRecoveryForm() {
        recoveryPresentation = recoveryPresentation.leaveForm()
        clearRecoveryMaterials()
    }

    private fun leaveProductRecovery() {
        recoveryPresentation = recoveryPresentation.leaveAll()
        clearRecoveryMaterials()
    }

    private fun clearRecoveryMaterials() {
        p4Pending = null
        p4Reply = null
        p4Factor = null
        p4FactorWait?.cancel(false)
        p4FactorWait = null
    }

    private fun clearP4Presentation(keepRecoveryFlow: Boolean = false){
        if (!keepRecoveryFlow) recoveryPresentation = recoveryPresentation.leaveAll()
        p4FormGeneration++
        credentialStage=null
        feedStage=null
        p4Pending=null
        p4Reply=null
        p4Factor=null
        p4FactorWait?.cancel(false)
        p4FactorWait=null
    }

    private fun <T> useP4(run:(ProductSession,()->Boolean)->T,discard:()->Unit={}, action:RecoveryAction?=null,
        received:(T)->Unit) =
        useForegroundOperation(null,run,discard,action,received)

    private fun <T> useForegroundOperation(label:String?,run:(ProductSession,()->Boolean)->T,
        discard:()->Unit={}, recoveryAction:RecoveryAction?=null, received:(T)->Unit) {
        stopWatching()
        val session=Runtime.session
        if(busy || session==null || runCatching{input()}.getOrNull()!=session.binding ||
            client.trim()!=session.clientId) {discard();return}
        val recoveryTicket = if (recoveryAction != null) {
            val next = recoveryFlow.start(recoveryAction) ?: run { discard();return }
            recoveryFlow = next
            next.serial
        } else null
        clearP4Presentation(keepRecoveryFlow = recoveryTicket != null)
        val f=foregroundEpoch.get()
        val e=Runtime.epoch.get()
        fun valid()=!background && Runtime.session===session && Runtime.epoch.get()==e && foregroundEpoch.get()==f
        status=label ?: getString(R.string.wf_edition_recovery_checking)
        busy=true
        Runtime.io.execute {
            try{
                if(!valid()) {show(e){};return@execute}
                val result=run(session,::valid)
                show(e){
                    if(valid() && (recoveryTicket == null || recoveryFlow.serial == recoveryTicket ||
                            recoveryAction == RecoveryAction.OLD)) received(result)
                }
            }catch(failure:LoginFailure){
                show(e){if(valid()){
                    if (signInNeeded(failure)) noteRefusal(session, failure)
                    if(recoveryTicket != null) recoveryFlow = recoveryFlow.failed(recoveryTicket)
                    val issue = CredentialStageIssue.from(failure)
                    status=if (issue != null) getString(issue.messageId)
                    else if (recoveryTicket == null) failureText(failure)
                    else getString(R.string.wf_host_recovery_unknown, if (failure.kind != FailureKind.OTHER) failureText(failure) else "").trim()

                }}
            }catch(_:Exception){
                show(e){if(valid()){
                    if(recoveryTicket != null) recoveryFlow = recoveryFlow.failed(recoveryTicket)
                    status=getString(R.string.wf_host_result_unknown)
                }}
            }finally{discard()}
        }
    }

    private fun saveDiagnostic(){
        if (productLocked) {
            invalidateDiagnostic()
            return
        }
        val ticket = diagnosticExport.requestSelection(diagnosticSessionSignal())
        refreshDiagnosticDisplay()
        if (ticket == null) return
        var launcher: androidx.activity.result.ActivityResultLauncher<String>? = null
        try {
            // A separate, local, transient registration key binds the system
            // result to this ticket. A recreated Activity cannot adopt it.
            val key = "diagnostic-export-" + java.util.UUID.randomUUID().toString()
            val created = activityResultRegistry.register(key, ActivityResultContracts.CreateDocument("application/json")) { destination ->
                launcher?.unregister()
                if (diagnosticLauncher === launcher) diagnosticLauncher = null
                receiveDiagnosticSelection(ticket, destination)
            }
            launcher = created
            diagnosticLauncher = created
            created.launch("Wayfinder-diagnostic.json")
        } catch (_: Exception) {
            launcher?.unregister()
            if (diagnosticLauncher === launcher) diagnosticLauncher = null
            diagnosticExport.chooserFailed(ticket)
            refreshDiagnosticDisplay()
        }
    }

    private fun receiveDiagnosticSelection(ticket: DiagnosticExportTicket, destination: Uri?) {
        if (productLocked) diagnosticExport.invalidate()
        val queued = diagnosticExport.selectionResult(ticket, destination != null && destination.scheme == "content", diagnosticSessionSignal())
        refreshDiagnosticDisplay()
        if (!queued || destination == null) return
        stopWatching()
        try {
            Runtime.io.execute {
                // Claim immediately before the original stream operation;
                // a connection change/close before this point drops the bytes.
                val content = diagnosticExport.beginWrite(ticket, diagnosticSessionSignal())
                val result = if (content != null) {
                    runCatching {
                        require(content.length<=1024)
                        requireNotNull(contentResolver.openOutputStream(destination,"w")).use { output ->
                            output.write(content.toByteArray(Charsets.UTF_8))
                        }
                    }.isSuccess
                } else null
                runOnUiThread {
                    diagnosticExport.observeSession(diagnosticSessionSignal())
                    if (result != null) diagnosticExport.finishWrite(ticket, result)
                    if (!isDestroyed) refreshDiagnosticDisplay()
                }
            }
        } catch (_: Exception) {
            diagnosticExport.scheduleFailed(ticket)
            refreshDiagnosticDisplay()
        }
    }

    private fun maintenanceActive() = reads.maintenance.active

    private fun hasStoredMaintenance() = maintenanceState.ref == null &&
        (storedOutcome != null || maintenanceVault.recent())

    private fun queryStoredMaintenance() {
        val session = Runtime.session ?: return
        val lease = productAuthority ?: return
        if (!hasStoredMaintenance() || maintenanceActive() || busy || watching || renewalPending ||
            !lease.grants.maintenance || !maintenanceVault.available() ||
            runCatching { input() }.getOrNull() != session.binding || client.trim() != session.clientId) return
        val epoch = Runtime.epoch.get()
        val foreground = foregroundEpoch.get()
        fun current() = !background && !productLocked && !watching && !renewalPending &&
            Runtime.epoch.get() == epoch && foregroundEpoch.get() == foreground && Runtime.session === session &&
            productAuthority === lease && lease.valid(SystemClock.elapsedRealtime()) && !maintenanceActive()
        if (!current()) return
        busy = true
        storedQueryFailed = false
        Runtime.io.execute {
            val outcome = runCatching {
                maintenanceVault.read(Runtime.keys, session.binding, ::current)?.query(lease.grants, ::current, Instant::now) {
                    snapshots.maintenance(session.binding, freshToken(session), Runtime.keys, it, ::current)
                }
            }.getOrNull()
            if (current() && coldReceiptIsTerminal(outcome?.phase)) maintenanceVault.clear()
            show(epoch) {
                if (!current()) return@show
                storedOutcome = outcome
                storedQueryFailed = outcome == null
            }
        }
    }

    private fun discardProductDraft() {
        p4FormGeneration++
        credentialStage=null
        feedStage=null
        productPlanSource=null
        if (maintenanceState.ref==null) {
            productPlanTarget=null
            productPlanCatalog=null
            productPlanKind=null
            productPlanKeepsPause=false
            maintenanceState=P3ConnectedState()
        } else maintenanceState=maintenanceState.interrupted()
    }

    private fun approvedObject(proof:ProductAuthorityLease, packet:P2ReadSnapshot, target:String, kind:P3Kind):Boolean =
        !background && !productLocked && !watching && !renewalPending && productAuthority===proof &&
            proof.valid(SystemClock.elapsedRealtime()) && proof.capabilities.has(packet.action) &&
            proof.changeBlock(productViews, kind, target, Instant.now()) == null &&
            packet.productGrants == proof.grants && packet.rows.singleOrNull { it.id==target }?.allowsProductAction(kind)==true &&
            productAllowsMutation(packet.productGrants,kind) && productAllowsMutation(proof.grants,kind)

    private fun currentObject(proof:ProductAuthorityLease, packet:P2ReadSnapshot, target:String, kind:P3Kind):Boolean =
        approvedObject(proof,packet,target,kind) && productViews[packet.action]===packet

    private fun reviewNames(
        state: P3ConnectedState, proof: ProductAuthorityLease, chain: ProductChainReview?, now: Instant,
    ): (String) -> String? {
        val allowed = maintenanceCatalogs.filter(proof.capabilities::has).toSet()
        val revision = chain?.revision ?: state.trial?.revision ?: productPlanSource?.revision
        return productReviewNames(productViews, allowed, proof.grants, revision, now, chain)
    }

    private fun verifiedNames(
        state: P3ConnectedState, proof: ProductAuthorityLease, kind: P3Kind?, target: String?,
        feed: StagedFeedRefresh?, chain: ProductChainReview?,
    ) = maintenanceNamesVerified(state, kind, target, feed, chain, reviewNames(state, proof, chain, Instant.now()))

    private fun maintenanceEvents(proof: ProductAuthorityLease): MaintenanceEvents {
        val scope = entryScope()
        val shown = maintenanceState
        fun current() = scopeActive(scope) && productAuthority === proof && proof.valid(SystemClock.elapsedRealtime()) &&
            maintenanceState === shown && proof.grants.maintenance
        return MaintenanceEvents(
            act = { item, intent ->
                if (current() && productViews[item.packet.action] === item.packet && item.generation == p4FormGeneration)
                    dispatchObject(proof, item, intent)
                else if (intent is ProductObjectIntent.Stage) intent.bytes.fill(0)
            },
            run = { request, arm -> if (current() && !busy) requestMaintenance(request, arm) },
            dismiss = { if (current()) dismissMaintenance(shown) },
            queryStored = { if (current()) queryStoredMaintenance() },
            dismissStored = { if (current()) dismissStoredMaintenance() },
        )
    }

    private fun dispatchObject(proof: ProductAuthorityLease, item: ObjectDisplay, intent: ProductObjectIntent) {
        val packet = item.packet
        val row = item.row
        val same = item.same && reads.maintenance.same(packet, row)
        fun eligible(kind: P3Kind) = !busy && !renewalPending && !maintenanceActive() && !hasStoredMaintenance() &&
            canPreviewStrict() && currentObject(proof, packet, row.id, kind) &&
            packet.rows.singleOrNull { it.id == row.id } === row
        fun bind(kind: P3Kind) {
            productPlanSource = packet
            productPlanTarget = row.id
            productPlanCatalog = packet.action
            productPlanKind = kind
            productPlanKeepsPause = kind == P3Kind.STRICT_CHECK && row.state == "paused"
        }
        when (intent) {
            is ProductObjectIntent.Preview -> {
                val request = intent.request
                if (eligible(request.kind) && productObjectPreview(packet, row, request.kind, request.candidate) == request) {
                    bind(request.kind)
                    requestMaintenance(request)
                }
            }
            is ProductObjectIntent.StartFeed -> if (intent.target == row.id && eligible(P3Kind.REFRESH_FEED) &&
                    packet.action == P2Capability.SUBSCRIPTIONS) {
                bind(P3Kind.REFRESH_FEED)
                stageApprovedFeed(intent.target)
            }
            is ProductObjectIntent.ReviewFeed -> if (same && eligible(P3Kind.REFRESH_FEED) &&
                    intent.receipt === item.feed && intent.receipt === currentFeedReview()) previewStagedFeed(intent.receipt)
            ProductObjectIntent.ClearFeed -> if (!busy && same && item.feed === feedStage) feedStage = null
            is ProductObjectIntent.Stage -> {
                val target = intent.target
                if (target == row.id && eligible(P3Kind.REFRESH_FEED) && canReplaceFeedSecret(proof.grants, packet, row)) {
                    bind(P3Kind.REFRESH_FEED)
                    stageProductFeed(target, intent.bytes)
                } else if (target == row.id && eligible(P3Kind.REPLACE_CREDENTIAL) &&
                        packet.action == P2Capability.PROXIES && row.details.kind in setOf("residential", "chain")) {
                    bind(P3Kind.REPLACE_CREDENTIAL)
                    stageNewCredential(target, intent.bytes)
                } else intent.bytes.fill(0)
            }
            is ProductObjectIntent.ReviewSecret -> if (same && eligible(P3Kind.REPLACE_CREDENTIAL) &&
                    intent.receipt === item.secret && intent.receipt === currentCredentialReview())
                previewStagedCredential(intent.receipt)
            ProductObjectIntent.ClearSecret -> if (!busy && same && item.secret === credentialStage) credentialStage = null
            ProductObjectIntent.DiscardDraft -> if (!busy && same && item.track && item.draft != null &&
                    (item.draft === credentialStage || item.draft === feedStage) &&
                    maintenanceState.ref == null && !maintenanceState.awaiting) discardProductDraft()
        }
    }

    private fun dismissMaintenance(current: P3ConnectedState) {
        if (maintenanceState !== current || busy || watching || current.awaiting ||
            (current.ref != null && current.outcome?.phase !in settledProductPhases)) return
        val refresh = productPlanCatalog
        maintenanceState = P3ConnectedState()
        discardProductDraft()
        if (current.ref != null) {
            productViews = emptyMap()
            clearStrictPresentation()
            if (refresh != null && allowProductRead(refresh)) readTyped(refresh, "catalog")
            else synchronizeProductHome()
        }
    }

    private fun stagedScope(target:String,kind:P3Kind):Boolean {
        if (productPlanTarget!=target || productPlanKind!=kind) return false
        val proof = productAuthority ?: return false
        val packet = productPlanSource ?: return false
        // A submitted operation keeps the page it was approved on; later reads do not replace it.
        return if (maintenanceState.ref!=null) approvedObject(proof,packet,target,kind)
            else currentObject(proof,packet,target,kind)
    }

    private fun currentChainReview(): ProductChainReview? {
        val kind = productPlanKind ?: return null
        if (kind !in inPlaceChainActions) return null
        val target = productPlanTarget ?: return null
        if (!stagedScope(target, kind)) return null
        val packet = productViews[P2Capability.PROXIES] ?: return null
        val state = maintenanceState
        val review = if (state.ref == null) productChainReview(productPlanSource, target, state.plan) else state.chain
        return review?.takeIf { it.kind == kind && it.target == target && it.matches(packet) }
    }

    private fun stageApprovedFeed(target:String) = stageProductFeed(target,null)

    private fun currentPausedCheck(): ProductPausedCheck? {
        val id = productPlanTarget ?: return null
        val packet = productPlanSource ?: return null
        if (!productPlanKeepsPause || !stagedScope(id, P3Kind.STRICT_CHECK)) return null
        return pausedCheckScope(packet, id)
    }

    private fun currentFeedReview(): StagedFeedRefresh? {
        val receipt = feedStage ?: return null
        val packet = productPlanSource ?: return null
        val proof = productAuthority ?: return null
        if (!receipt.matchesSource(packet) || !receipt.canReviewAt(Instant.now()) ||
            !stagedScope(receipt.target, P3Kind.REFRESH_FEED)) return null
        val row = packet.rows.singleOrNull { it.id == receipt.target } ?: return null
        if (receipt.replacesCredential && !canReplaceFeedSecret(proof.grants, packet, row)) return null
        return receipt
    }

    private fun currentCredentialReview(): StagedCredential? {
        val receipt = credentialStage ?: return null
        val packet = productPlanSource ?: return null
        if (!stagedScope(receipt.target, P3Kind.REPLACE_CREDENTIAL) || !receipt.currentFor(packet, Instant.now())) return null
        return receipt
    }

    private fun stageProductFeed(target:String,replacement:ByteArray?){
        fun allowed():Boolean {
            if (!stagedScope(target,P3Kind.REFRESH_FEED)) return false
            if (replacement==null) return true
            val packet=productPlanSource ?: return false
            val row=packet.rows.singleOrNull { it.id==target } ?: return false
            return canReplaceFeedSecret(productAuthority?.grants ?: return false,packet,row)
        }
        if(maintenanceActive() || hasStoredMaintenance() || !allowed()) {replacement?.fill(0);return}
        feedStage = null
        useForegroundOperation(getString(R.string.wf_host_feed_checking),
            {s,live->snapshots.stageApprovedFeed(s.binding,freshToken(s),Runtime.keys,target,replacement) {
                live() && allowed()
            }},discard={replacement?.fill(0)}){receipt->
            if (allowed() && productPlanSource?.let(receipt::matchesSource) != true) {
                status=getString(R.string.wf_host_feed_changed)
            } else if (allowed()) {
                feedStage=receipt
                status=if (!receipt.canReviewAt(Instant.now()))
                    getString(R.string.wf_host_feed_review_only)
                else getString(R.string.wf_host_feed_ready)
            }
        }
    }

    private fun previewStagedFeed(receipt:StagedFeedRefresh){
        if(receipt!==feedStage || maintenanceState.awaiting || maintenanceState.plan!=null || maintenanceState.ref!=null)return
        sendMaintenance(feedPreviewRequest(receipt))
    }

    private fun stageNewCredential(target:String, secret:ByteArray){
        if (!stagedScope(target,P3Kind.REPLACE_CREDENTIAL)) {secret.fill(0);return}
        useP4({s,live->snapshots.stageCredential(s.binding,freshToken(s),Runtime.keys,target,secret) {
            live() && stagedScope(target,P3Kind.REPLACE_CREDENTIAL)
        }},
            {secret.fill(0)}) { receipt->
            if (!stagedScope(target,P3Kind.REPLACE_CREDENTIAL)) return@useP4
            if (productPlanSource?.let { receipt.currentFor(it, Instant.now()) } != true) {
                status = getString(R.string.wf_stage_scope_changed)
                return@useP4
            }
            credentialStage=receipt
            status=getString(R.string.wf_edition_credential_staged)
        }
    }

    private fun previewStagedCredential(receipt:StagedCredential){
        if(receipt!==credentialStage || maintenanceState.awaiting || maintenanceState.ref!=null)return
        if (currentCredentialReview() !== receipt) return
        sendMaintenance(credentialPreviewRequest(receipt))
    }

    private fun beginReplacement(previous:String,alias:String) {
        useP4({s,live->snapshots.replacementNew(s.binding,freshToken(s),Runtime.keys,previous,alias,live)},action=RecoveryAction.NEW) { receipt->
            recoveryFlow = recoveryFlow.awaiting(recoveryFlow.serial, receipt, Instant.now())
            p4Pending = receipt.takeIf { recoveryFlow.phase == RecoveryPhase.AWAITING_OLD }
            status=getString(R.string.wf_host_replacement_waiting)
        }
    }

    private fun approveReplacement(approval:ReplacementApproval) {
        val proof = productAuthority
        val actor = oldPhoneIdentity() ?: return
        useP4({ session, live ->
            fun ready() = live() && (productAuthority === proof && oldPhoneIdentity() == actor &&
                recoveryFlow.role == RecoveryRole.OLD_PHONE)
            check(ready())
            snapshots.replacementOld(session.binding, freshToken(session), Runtime.keys,
                approval.operation, approval.newDevice, approval.code, ::ready)
        }, action = RecoveryAction.OLD) {
            recoveryFlow = recoveryFlow.replaced(recoveryFlow.serial)
            Runtime.session?.let { retireLogin(it, FailureKind.REVOKED) }
            status=getString(R.string.wf_host_replacement_done)
        }
    }

    private fun performRecovery(mode:RecoveryMode,code:String,alias:String,factorMode:RecoveryFactorMode) {
        val action = when (mode) {
            RecoveryMode.REDEEM -> RecoveryAction.REDEEM
            RecoveryMode.REISSUE -> RecoveryAction.REISSUE
            RecoveryMode.CONFIRM -> RecoveryAction.CONFIRM
        }
        useP4({s,live->
            snapshots.recovery(s.binding,freshToken(s),Runtime.keys,mode,code,alias,live,factorMode) { prompt->
                val waiter=CompletableFuture<String>()
                runOnUiThread {
                    if(live() && (recoveryFlow.action == action)){
                        p4FactorWait=waiter
                        p4Factor=prompt
                    }else waiter.cancel(false)
                }
                try{
                    awaitIndependentProof(prompt,waiter,Instant.now())
                }finally{
                    runOnUiThread { if(p4FactorWait===waiter){p4Factor=null;p4FactorWait=null} }
                }
            }
        },action=action) { outcome->
            recoveryFlow = recoveryFlow.received(recoveryFlow.serial, outcome)
            p4Reply=outcome.takeIf { recoveryFlow.phase in
                setOf(RecoveryPhase.RECOVERED,RecoveryPhase.REISSUED,RecoveryPhase.SAVED) }
            status=getString(R.string.wf_edition_recovery_receipt)
        }
    }

    private fun cancelOperationPrompt() {
        // Revocation, invitation and strict writes have an outstanding worker.
        // Only its own completion can release busy, or it could release a newer read.
        operationPrompt?.let {
            operationPrompt = null
            it.cancel()
        }
        // A maintenance preview asks for consent before it starts any worker.
        maintenancePrompt?.let {
            maintenancePrompt = null
            it.cancel()
            busy = false
        }
    }

    private fun validProductRequest(req:P3Request):Boolean {
        val proof=productAuthority ?: return false
        val kind=productPlanKind ?: return false
        if (background || productLocked || watching || renewalPending || hasStoredMaintenance() || !proof.valid(SystemClock.elapsedRealtime()) ||
            !proof.grants.maintenance) return false
        val state=maintenanceState
        if (req.action in setOf(P3Action.APPLY, P3Action.CONFIRM) &&
            !verifiedNames(state, proof, kind, productPlanTarget,
                if (kind == P3Kind.REFRESH_FEED) currentFeedReview() else null, currentChainReview())) return false
        if (req.action.requiresBusinessHealth() &&
            proof.maintenanceBlock(productViews, kind, productPlanTarget, Instant.now(), state.trial) != null) return false
        return when(req.action) {
            P3Action.PREVIEW -> !maintenanceActive() && req.kind==kind && stagedScope(req.target,kind) &&
                (!productPlanKeepsPause || req.pausedCheck != null && req.pausedCheck == currentPausedCheck()) &&
                when(kind) {
                    P3Kind.REFRESH_FEED -> currentFeedReview()?.let {
                        req.feedReview === it && req == feedPreviewRequest(it)
                    } == true
                    P3Kind.REPLACE_CREDENTIAL -> currentCredentialReview()?.let { credentialPreviewRequest(it)==req }==true
                    else -> productPlanSource?.let { packet ->
                        packet.rows.singleOrNull { it.id==req.target }?.let {
                            productObjectPreview(packet,it,kind,req.candidate)==req
                        }
                    }==true
                }
            P3Action.APPLY -> req.plan!=null && state.plan===req.plan && req.plan.kind==kind &&
                req.ref==req.plan.ref && req.plan.expires.isAfter(Instant.now()) &&
                (kind != P3Kind.REFRESH_FEED || currentFeedReview()?.matchesProductPlan(req.plan.rows,Instant.now()) == true) &&
                (kind != P3Kind.REPLACE_CREDENTIAL || currentCredentialReview()?.matchesPlan(req.plan.rows) == true) &&
                (!productPlanKeepsPause || currentPausedCheck()?.matches(req.plan.rows) == true) &&
                (kind !in inPlaceChainActions || currentChainReview() != null) &&
                stagedScope(productPlanTarget ?: return false,kind)
            P3Action.STATUS -> req.ref!=null && state.ref==req.ref
            P3Action.CONFIRM, P3Action.ROLLBACK -> req.ref!=null && state.ref==req.ref &&
                !state.awaiting && state.outcome?.phase=="awaitingConfirmation" &&
                productAllowsMutation(proof.grants,kind) &&
                (req.action==P3Action.ROLLBACK || state.trial!=null && state.outcome.confirmBy?.isAfter(Instant.now())==true &&
                    (!productPlanKeepsPause || state.trial.pausedCheck != null && state.trial.pausedCheck == currentPausedCheck()) &&
                    (kind !in inPlaceChainActions || state.trial.chain != null && state.trial.chain == currentChainReview()) &&
                    (kind != P3Kind.REFRESH_FEED || currentFeedReview()?.let { receipt ->
                        productPlanSource?.rows?.singleOrNull { it.id == receipt.target }?.alias == state.trial.alias
                    } == true))
        }
    }

    private fun requestMaintenance(req:P3Request, arm: (() -> Unit)? = null){
        if (!validProductRequest(req)) return
        if(req.action!=P3Action.APPLY){sendMaintenance(req, arm);return}
        val active=Runtime.session ?: return
        val plan=req.plan ?: return
        if(busy || background || maintenanceState.plan!==plan || req.ref!=plan.ref ||
            !Instant.now().isBefore(plan.expires))return
        if(!LocalDeviceConfirmation.available(this)){
            status=getString(R.string.wf_host_confirm_unavailable)
            maintenanceState=maintenanceState.copy(label=status)
            return
        }
        val e=Runtime.epoch.get()
        val f=foregroundEpoch.get()
        val signal=CancellationSignal()
        maintenancePrompt=signal
        busy=true
        if(!LocalDeviceConfirmation.prompt(this,plan::signInput,signal){approved->
            if(maintenancePrompt!==signal)return@prompt
            maintenancePrompt=null
            busy=false
            if(!approved || background || Runtime.session!==active || Runtime.epoch.get()!=e ||
                foregroundEpoch.get()!=f || maintenanceState.plan!==plan || !Instant.now().isBefore(plan.expires)){
                status=getString(R.string.wf_host_confirm_incomplete)
                maintenanceState=maintenanceState.copy(label=status)
                return@prompt
            }
            sendMaintenance(req, arm)
        }){
            cancelOperationPrompt()
            status=getString(R.string.wf_host_confirm_launch_failed)
            maintenanceState=maintenanceState.copy(label=status)
        }
    }

    private fun sendMaintenance(req:P3Request, arm: (() -> Unit)? = null) {
        if (!validProductRequest(req)) return
        stopWatching()
        val session=Runtime.session ?: return
        if (busy || runCatching { input() }.getOrNull()!=session.binding || client.trim()!=session.clientId) return
        val epoch=Runtime.epoch.get()
        val foreground=foregroundEpoch.get()
        val proof=productAuthority
        val catalog=productPlanCatalog
        val target=productPlanTarget
        val kind=productPlanKind
        val feed = if (kind == P3Kind.REFRESH_FEED &&
            req.action in setOf(P3Action.PREVIEW, P3Action.APPLY, P3Action.CONFIRM)) currentFeedReview() ?: return else null
        val credential = if (kind == P3Kind.REPLACE_CREDENTIAL &&
            req.action in setOf(P3Action.PREVIEW, P3Action.APPLY)) currentCredentialReview() ?: return else null
        val keepPaused = productPlanKeepsPause
        val chain = currentChainReview()
        val needsChain = kind in inPlaceChainActions &&
            req.action in setOf(P3Action.APPLY, P3Action.CONFIRM)
        if (needsChain && chain == null) return
        val pausedCheck = if (keepPaused) currentPausedCheck() else null
        val reviewed = maintenanceState
        val verifiedTrial = reviewed.trial
        val checkNames = req.action in setOf(P3Action.APPLY, P3Action.CONFIRM)
        val needsCheck = keepPaused && req.action !in setOf(P3Action.STATUS, P3Action.ROLLBACK)
        if (needsCheck && pausedCheck == null) return
        fun current() = !background && foregroundEpoch.get()==foreground &&
            Runtime.epoch.get()==epoch && Runtime.session===session &&
            (!productLocked && productAuthority===proof &&
                proof?.valid(SystemClock.elapsedRealtime())==true)
        if (!current()) return
        if (req.action.canArmFeedback()) arm?.invoke()
        maintenanceState=if(req.action==P3Action.PREVIEW) P3ConnectedState(label=getString(R.string.wf_host_maintenance_checking))
            else P3ConnectedState(ref=req.ref,awaiting=true,label=getString(R.string.wf_host_maintenance_submitting),chain=chain)
        busy=true
        Runtime.io.execute {
            if (!current()) { show(epoch) {}; return@execute }
            try {
                fun eligible() = current() && (!req.action.requiresBusinessHealth() ||
                          proof != null && kind != null && !renewalPending &&
                          proof.maintenanceBlock(productViews, kind, target, Instant.now(), verifiedTrial) == null) &&
                          (!checkNames || proof != null && verifiedNames(reviewed, proof, kind, target, feed, chain)) &&
                          (feed == null || feed === currentFeedReview()) &&
                        (credential == null || credential === currentCredentialReview()) &&
                        (!needsChain || chain == currentChainReview()) &&
                        (!needsCheck || pausedCheck == currentPausedCheck())
                if (req.action == P3Action.APPLY) {
                    val saved = runCatching {
                        val handle = requireNotNull(MaintenanceReceiptHandle.from(req, Instant.now()))
                        maintenanceVault.save(Runtime.keys, session.binding, handle) {
                            eligible() && !renewalPending && req.plan?.expires?.isAfter(Instant.now()) == true
                        }
                    }
                    if (saved.isFailure) {
                        show(epoch) {
                            if (current()) {
                                status = getString(R.string.wf_change_store_failed)
                                maintenanceState = P3ConnectedState(label = status)
                            }
                        }
                        return@execute
                    }
                }
                val result=snapshots.maintenance(session.binding,freshToken(session),Runtime.keys,req,::eligible)
                val outcome=result.outcome
                if (req.ref != null && result.error == null && current() &&
                    coldReceiptIsTerminal(outcome?.phase)) maintenanceVault.clear()
                // A status reply alone cannot prove that the original remote path still works.
                // Never replay the command when a read fails. Preserve the reference for polling.
                val trial=if (result.error==null &&
                    outcome?.phase=="awaitingConfirmation" && req.ref!=null &&
                    catalog!=null && target!=null && kind!=null &&
                    proof?.capabilities?.has(catalog)==true && current() &&
                    (!keepPaused || pausedCheck != null && pausedCheck == currentPausedCheck())) runCatching {
                    val read=snapshots.queryTyped(session.binding,freshToken(session),Runtime.keys,catalog,"catalog",::current)
                    if (read.productGrants != proof.grants) null
                    else checkedTrialRead(read,catalog,target,kind,outcome,req.ref,Instant.now(),pausedCheck,chain)
                }.getOrNull() else null
                show(epoch) {
                    if(current()) {
                        val label=when(result.error){
                            "forbidden" -> getString(R.string.wf_host_maintenance_forbidden)
                            "approvalExpired" -> getString(R.string.wf_host_maintenance_expired)
                            "staleRevision" -> getString(R.string.wf_host_maintenance_stale)
                            "localActionRequired" -> getString(R.string.wf_host_maintenance_local)
                            "guardUnhealthy" -> getString(R.string.wf_host_maintenance_guard)
                            "unsupported" -> getString(R.string.wf_host_maintenance_unsupported)
                            "unavailable" -> when {
                                !result.retryable -> getString(R.string.wf_host_maintenance_unavailable)
                                req.action == P3Action.PREVIEW -> getString(R.string.wf_host_maintenance_preview_not_ready)
                                else -> getString(R.string.wf_host_maintenance_query_retry)
                            }
                            null -> if(result.plan!=null) getString(R.string.wf_host_maintenance_preview_ready) else getString(R.string.wf_host_maintenance_status_read)
                            else -> getString(R.string.wf_host_maintenance_result_unknown)
                        }
                        maintenanceState=P3ConnectedState(result.plan,req.ref,result.outcome,result.outcome==null&&req.ref!=null,label,trial,chain)
                        status=label
                    }
                }
            } catch (failure:LoginFailure) {
                show(epoch) { if(current()) {
                        maintenanceState=maintenanceState.interrupted().copy(chain=chain,
                        label = if (req.ref != null) getString(R.string.wf_host_maintenance_query_only, failureText(failure)) else failureText(failure))
                    status=maintenanceState.label
                } }
            } catch (_:Exception) {
                show(epoch) { if(current()) {
                    maintenanceState=maintenanceState.interrupted().copy(label=getString(R.string.wf_host_maintenance_unconfirmed),chain=chain)
                    status=maintenanceState.label
                } }
            }
        }
    }

    private fun presentScannedCode(code: ScannedPairCode) {
        when (code) {
            is ScannedPairCode.Address -> beginTrustedSetup(code.locator)
            is ScannedPairCode.Invitation -> {
                if (productWelcome) openProductSetup(false)
                scannedQr = code.pairing
                productCaptureIssue = null
                status = getString(R.string.wf_workspace_pair_loaded)
            }
        }
    }

    private fun readQrBitmap(load:()->Bitmap) {
        if(busy) return
        val e=Runtime.epoch.get()
        val pairRead = productPairReadGeneration
        // Start this guard after returning from the picker, which intentionally leaves the app.
        val foreground = foregroundEpoch.get()
        fun canPresent() = !background && !isFinishing && !isDestroyed && foregroundEpoch.get() == foreground &&
            productPairSheet && productPairReadGeneration == pairRead &&
                !productLocked && !needsUnbind && setup.step == null
        scannedQr=null
        busy=true
        Runtime.io.execute {
            var failure = ProductCaptureIssue.PHOTO_UNAVAILABLE
            try {
                val bitmap=load()
                failure = ProductCaptureIssue.INVALID
                val text = try { decodePairQr(bitmap) } finally { bitmap.recycle() }
                failure = ProductCaptureIssue.OTHER_CODE
                val code = scannedPairCode(text, true, Instant.now())
                show(e) {
                    if (canPresent()) presentScannedCode(code)
                }
            } catch (error: Exception) {
                val issue = productCaptureReadFailure(error, failure)
                show(e) {
                    if (canPresent()) productCaptureIssue = issue
                }
            }
        }
    }

    private fun acceptQr(value:QrPairing) {
        if(scannedQr!==value || !value.expires.isAfter(Instant.now()))return
        when (productPairImport(persistedBinding, Runtime.session?.binding, value.binding)) {
            ProductPairImport.BLOCK_EXISTING -> {
                closeProductPairSheet()
                status = getString(R.string.wf_host_pairing_binding_conflict)
                return
            }
            ProductPairImport.KEEP_SESSION -> closeProductPairSheet()
            ProductPairImport.LOAD_NEW -> {
                clear(forgetConnection = false)
                showBinding(value.binding, "")
                closeProductPairSheet()
            }
        }
        Runtime.pairing.approve(value, pairingOwner())
        status=if (loggedIn) getString(R.string.wf_host_pairing_identity_checked)
            else getString(R.string.wf_edition_pair_imported)
    }

    private fun currentImportedDeadline() = Runtime.pairing.availableUntil(
        runCatching { input() }.getOrNull(), pairingOwner())

    private fun sendPair() {
        if ((background || productLocked ||
                Runtime.session?.awaitingApprovalUntil?.isAfter(Instant.now()) == true)) return
        val session = Runtime.session ?: return
        if (busy || runCatching { input() }.getOrNull() != session.binding ||
            client.trim() != session.clientId) return
        val alias = phoneAlias.trim()
        if (!validDeviceAlias(alias)) return
        val claim = invitation.ifEmpty { Runtime.pairing.consume(session.binding, pairingOwner()) ?: return }
        if (!validInvitation(claim)) return
        stopWatching()
        forgetProductAuthority()
        invitation = ""
        Runtime.pairing.clear()
        pairReceipt = null
        val epoch = Runtime.epoch.get()
        val foreground = foregroundEpoch.get()
        fun current() = !background && foregroundEpoch.get() == foreground &&
            Runtime.epoch.get() == epoch && Runtime.session === session
        busy = true
        status = getString(R.string.wf_host_pairing_submitting)
        Runtime.io.execute {
            if (!current()) { show(epoch) {}; return@execute }
            try {
                val receipt = snapshots.pair(session.binding,freshToken(session),Runtime.keys,claim,alias,::current)
                show(epoch) {
                    if (current()) {
                        pairReceipt = receipt
                        session.awaitingApprovalUntil = receipt.expiresAt
                        phoneAlias = ""
                        productCaptureIssue = null
                        productPairSheet = true
                        status = getString(R.string.wf_host_pairing_requested)
                    }
                }
            } catch (e: LoginFailure) {
                show(epoch) {
                    if (!current()) return@show
                    if (signInNeeded(e)) noteRefusal(session, e)
                    status = failureText(e)
                }
            } catch (_: Exception) {
                show(epoch) { if (current()) status = getString(R.string.wf_host_pairing_unverified) }
            }
        }
    }

    private fun stopWatching() {
        if (!watching) return
        watchEpoch.incrementAndGet()
        watching=false
        watchedTopic=null
        busy=false
        watchDetails?.cancel()
        watchDetails=null
        snapshots.cancel()
    }

    private fun watchTyped(action:P2Capability,target:String) {
        val session=Runtime.session ?: return
        if (!allowProductRead(action, events = true)) return
        if(busy || !privateObjectId.matches(target) ||
            runCatching { input() }.getOrNull()!=session.binding || session.clientId!=client.trim()) return
        stopWatching()
        val e=Runtime.epoch.get()
        val f=foregroundEpoch.get()
        val watch=watchEpoch.incrementAndGet()
        val proof = productAuthority?.takeIf { target == "catalog" && it.grants.snapshotDetails }
        // Each client owns its cancellable socket. An in-flight read must never
        // replace the event socket or survive leaving the foreground.
        val details = proof?.let { newSnapshotClient() }
        watchDetails = details
        val initial = productViews[action]
        fun current()=!background && foregroundEpoch.get()==f && Runtime.epoch.get()==e &&
            watchEpoch.get()==watch && Runtime.session===session
        fun detailsCurrent() = current() && !productLocked && proof != null && productAuthority === proof &&
            proof.valid(SystemClock.elapsedRealtime())
        fun showWatch(update:()->Unit)=runOnUiThread { if(current()&&!isFinishing&&!isDestroyed){update();busy=false;syncLogin()} }
        watching=true
        watchedTopic=action to target
        busy=true
        status=getString(R.string.wf_host_watching_start)
        Runtime.io.execute {
            val windows=ProductWatchRetry()
            var delivered=false
            var latest = initial
            val reader = details?.let { environment.reader(session, credentials, ::detailsCurrent, it) }
            fun publish(event: P2ReadSnapshot?) {
                val snap = if (proof != null && reader != null) {
                    readProductWatch(action, event, latest, proof, SystemClock::elapsedRealtime, ::detailsCurrent) {
                        reader.page(proof, action)
                    }
                } else event
                if (snap == null) return
                latest = snap
                delivered = true
                showWatch {
                    if (proof != null && !detailsCurrent()) return@showWatch
                    if (allowProductRead(action, events = true)) {
                        productViews = productViews + (action to snap)
                        if (watchGaps.pending) {
                            watchGaps = watchGaps.refreshed(mapOf(action to snap), productAuthority, SystemClock.elapsedRealtime())
                            recheckDrafts()
                        }
                        panel = P0StatusPanel(P0ReadPhase.READ_COMPLETE)
                    }
                    status = getString(R.string.wf_edition_watching)
                }
            }
            fun pause(millis: Long) {
                val deadline=System.nanoTime()+TimeUnit.MILLISECONDS.toNanos(millis)
                while(current() && System.nanoTime()<deadline)Thread.sleep(100)
            }
            try {
                while (current()) {
                    delivered=false
                    var failed: LoginFailure? = null
                    val stop=try {
                        snapshots.watch(session.binding,freshToken(session),Runtime.keys,action,target,::current,
                            heartbeat = { if (details != null) publish(null) }, publish = ::publish)
                    } catch (failure:LoginFailure) {
                        if(!current())break
                        failed=failure
                        P2WatchStop.DISCONNECTED
                    } catch (_:Exception){P2WatchStop.RESYNC}
                    if(!current() || stop==P2WatchStop.CANCELLED)break
                    if (stop == P2WatchStop.UNSUPPORTED || watchCapabilityChanged(stop, failed)) {
                        showWatch {
                            // A new session no longer offers this stream or read. Discard all old grants.
                            forgetProductAuthority()
                            panel = P0StatusPanel(P0ReadPhase.RECHECK)
                            status = getString(R.string.wf_host_watching_protocol_changed)
                            stopWatching()
                        }
                        break
                    }
                    val wait=windows.next(delivered,failed)
                    if (!watchRefused(failed) && interruptedWatch(stop, delivered, failed, wait)) {
                        showWatch {
                            val reason = if (stop == P2WatchStop.RESYNC || failed?.kind == FailureKind.SERVICE_UNAVAILABLE)
                                ProductReadGap.RECHECKING else ProductReadGap.DISCONNECTED
                            watchGaps = watchGaps.interrupt(action, productViews[action], reason)
                            status = if (stop == P2WatchStop.RESYNC) getString(R.string.wf_host_watching_gap)
                                else getString(R.string.wf_host_watching_interrupted)
                        }
                    }
                    if (wait==null) {
                        showWatch {
                            if (watchRefused(failed)) {
                                noteRefusal(session, failed)
                                forgetProductAuthority()
                                panel=P0StatusPanel(P0ReadPhase.RECHECK)
                            }
                            status = getString(R.string.wf_host_watching_stopped, if (failed != null) failureText(failed) else getString(R.string.wf_host_watching_no_snapshot))
                            stopWatching()
                        }
                        break
                    }
                    pause(wait)
                }
            } finally {
                showWatch{if(current()){watchDetails=null;watching=false;watchedTopic=null}}
            }
        }
    }

    private fun allowProductRead(action: P2Capability, events: Boolean = false): Boolean {
        val proof = productAuthority ?: return false
        return proof.valid(SystemClock.elapsedRealtime()) && proof.capabilities.has(action) &&
            (!events || proof.capabilities.has(P2Capability.EVENTS))
    }

    private fun synchronizeProductHome() {
        val session = Runtime.session ?: return
        val proof = productAuthority ?: return
        if (productLocked || background || busy ||
            !proof.valid(SystemClock.elapsedRealtime()) || productHomeCatalogs.none(proof.capabilities::has)) return
        if (runCatching { input() }.getOrNull() != session.binding || client.trim() != session.clientId) {
            bindingChanged()
            return
        }
        stopWatching()
        val epoch = Runtime.epoch.get()
        val foreground = foregroundEpoch.get()
        fun current() = !background && !productLocked && foregroundEpoch.get() == foreground &&
            Runtime.epoch.get() == epoch && Runtime.session === session && productAuthority === proof &&
            proof.valid(SystemClock.elapsedRealtime())
        busy = true
        status = getString(R.string.wf_host_sync_home)
        Runtime.io.execute {
            val read = runCatching { environment.reader(session, credentials, ::current, snapshots).home(proof) }
            show(epoch) {
                if (!current()) return@show
                val fresh = read.getOrNull()
                if (fresh == null) {
                    if (retainReadHistory(read.exceptionOrNull(), productHomeCatalogs.filter(proof.capabilities::has), session))
                        return@show
                    noteRefusal(session, read.exceptionOrNull())
                    forgetProductAuthority()
                    panel = P0StatusPanel(P0ReadPhase.RECHECK)
                    status = getString(R.string.wf_host_home_unverified, failureText(read.exceptionOrNull()))
                    return@show
                }
                productViews = (productViews - productHomeCatalogs.toSet()) + fresh
                watchGaps = watchGaps.refreshed(fresh, proof, SystemClock.elapsedRealtime())
                recheckDrafts()
                panel = P0StatusPanel(P0ReadPhase.READ_COMPLETE)
                status = resources.getQuantityString(R.plurals.wf_host_home_synced, fresh.size, fresh.size)
            }
        }
    }

    private fun readEarlierEvents(before: Long) {
        val action = P2Capability.OVERVIEW
        val base = productViews[action] ?: return
        val authority = productAuthority ?: return
        val session = Runtime.session ?: return
        val shown = base.details.events ?: return
        if (busy || watching || background || productLocked || before <= 0 ||
            base.details.nextBefore != before || shown.size >= 256 || !allowProductRead(action) ||
            !base.productGrants.snapshotDetails || !authority.grants.snapshotDetails ||
            runCatching { input() }.getOrNull()!=session.binding || session.clientId!=client.trim()) return
        val epoch = Runtime.epoch.get()
        val foreground = foregroundEpoch.get()
        fun current() = !background && !productLocked && foregroundEpoch.get() == foreground &&
            Runtime.epoch.get() == epoch && Runtime.session === session && productAuthority === authority &&
            authority.valid(SystemClock.elapsedRealtime()) && productViews[action] === base
        busy = true
        status = getString(R.string.wf_host_reading_earlier)
        Runtime.io.execute {
            val read = runCatching {
                environment.reader(session, credentials, ::current, snapshots).page(authority, action, before)
            }
            show(epoch) {
                if (!current()) return@show
                val page = read.getOrNull()
                val more = page?.details?.events
                if (page == null && transientFailure(read.exceptionOrNull())) {
                    status = getString(R.string.wf_host_events_failed, failureText(read.exceptionOrNull()))
                } else if (page == null || more == null || base.details.role != page.details.role ||
                    page.productGrants != base.productGrants || page.revision != base.revision) {
                    noteRefusal(session, read.exceptionOrNull())
                    forgetProductAuthority()
                    panel = P0StatusPanel(P0ReadPhase.RECHECK)
                    status = if (page == null) getString(R.string.wf_host_events_recheck, failureText(read.exceptionOrNull()))
                        else getString(R.string.wf_host_events_changed)
                } else {
                    // A history read cannot renew a cached route, metric or authorization.
                    val merged = (shown + more).distinct().sortedByDescending { it.at }.take(256)
                    productViews = productViews + (action to base.copy(details=base.details.copy(
                        events=merged, nextBefore=page.details.nextBefore)))
                    status = getString(R.string.wf_host_events_read)
                }
            }
        }
    }

    private fun readTyped(action: P2Capability, target: String) {
        if (!allowProductRead(action)) return
        stopWatching()
        val session = Runtime.session ?: return
        if (busy) return
        if (runCatching { input() }.getOrNull() != session.binding || client.trim() != session.clientId) {
            bindingChanged()
            return
        }
        val epoch = Runtime.epoch.get()
        val readEpoch = foregroundEpoch.get()
        val proof = productAuthority
        fun current() = !background && foregroundEpoch.get() == readEpoch &&
            Runtime.epoch.get() == epoch && Runtime.session === session && productAuthority === proof
        busy = true
        status = getString(R.string.wf_edition_reading)
        Runtime.io.execute {
            if (!current()) { show(epoch) {}; return@execute }
            try {
                check(target == "catalog")
                val value = environment.reader(session, credentials, ::current, snapshots)
                    .page(requireNotNull(proof), action)
                show(epoch) {
                    if (current()) {
                        if (allowProductRead(action)) {
                            productViews = productViews + (action to value)
                            watchGaps = watchGaps.refreshed(mapOf(action to value), proof, SystemClock.elapsedRealtime())
                            recheckDrafts()
                            panel = P0StatusPanel(P0ReadPhase.READ_COMPLETE)
                        }
                        status = getString(R.string.wf_edition_read_done)
                    }
                }
            } catch (e: LoginFailure) {
                show(epoch) { if (current()) {
                    if (retainReadHistory(e, listOf(action), session)) return@show
                    noteRefusal(session, e)
                    forgetProductAuthority()
                    panel = P0StatusPanel(P0ReadPhase.RECHECK)
                    status = failureText(e)
                } }
            } catch (_: Exception) {
                show(epoch) { if (current()) {
                    forgetProductAuthority()
                    panel = P0StatusPanel(P0ReadPhase.RECHECK)
                    status = getString(R.string.wf_edition_read_failed)
                } }
            }
        }
    }

    private fun copyPublic() {
        try {
            val pub=Runtime.keys.publicKey()
            val record="{\"deviceId\":\""+sha256(pub).hex()+"\",\"publicKey\":\""+pub.url64()+"\"}"
            getSystemService(ClipboardManager::class.java).setPrimaryClip(ClipData.newPlainText(getString(R.string.wf_edition_key_clip_label),record))
            status=getString(R.string.wf_edition_key_copied)
        } catch (_:Exception) { status=getString(R.string.wf_host_key_create_failed) }
    }

    // Ends the session. The saved connection and its trial receipt go only when they are forgotten.
    private fun clear(forgetConnection: Boolean) {
        foregroundRead.cancel()
        setup.exit()
        invalidateDiagnostic()
        strictOperation = null
        if (forgetConnection) {
            strictReceiptVault.clear()
            maintenanceVault.clear()
        }
        forgetProductAuthority()
        cancelOperationPrompt()
        clearP4Presentation()
        stopWatching()
        closeProductPairSheet()
        Runtime.pairing.clear()
        synchronized(Runtime) {
            Runtime.epoch.incrementAndGet()
            Runtime.pending=null
            Runtime.session=null
        }
        if(forgetConnection){
            Runtime.savedConnections.delete { bindingVault.clear() }
            persistedBinding=false
        }
        snapshots.cancel()
        syncLogin()
        busy=false
        panel=P0StatusPanel()
        invitation = ""
        pairReceipt = null
        maintenanceState = P3ConnectedState()
        refusal = null
        status=if (persistedBinding) getString(R.string.wf_host_session_cleared_saved) else getString(R.string.wf_host_session_cleared)
    }

    private fun show(ticket: Long, onDiscard: () -> Unit = {}, apply: () -> Unit) = runOnUiThread {
        if (!isFinishing && !isDestroyed && Runtime.epoch.get()==ticket) {
            apply()
            busy=false
            syncLogin()
        } else onDiscard()
    }

    private fun error(ticket:Long,stage:String) = show(ticket) {
        if (!background) status=stage
    }
}

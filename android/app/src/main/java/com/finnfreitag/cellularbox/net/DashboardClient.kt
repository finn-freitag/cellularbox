package com.finnfreitag.cellularbox.net

import android.content.Context
import android.os.PowerManager
import com.finnfreitag.cellularbox.BuildConfig
import com.finnfreitag.cellularbox.GatewayState
import com.finnfreitag.cellularbox.config.Prefs
import com.finnfreitag.cellularbox.store.OfflineQueueDb
import com.finnfreitag.cellularbox.telephony.MmsSender
import com.finnfreitag.cellularbox.telephony.SimHelper
import com.finnfreitag.cellularbox.telephony.SmsSender
import com.finnfreitag.cellularbox.telephony.UssdRunner
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import org.json.JSONArray
import org.json.JSONObject
import java.util.concurrent.atomic.AtomicBoolean

class DashboardClient(
    private val context: Context,
    private val scope: CoroutineScope,
    val httpClient: OkHttpClient
) {
    private val running = AtomicBoolean(false)
    private var reconnectJob: Job? = null
    private var heartbeatJob: Job? = null

    @Volatile
    private var webSocket: WebSocket? = null

    @Volatile
    private var connected = false

    private var backoffMs = 1500L

    /** Invoked when a connect attempt fails while the phone has no network at all. */
    var onNoNetwork: (() -> Unit)? = null

    /** Highest log seq sent on the current connection (re-sent from the last ack after reconnects). */
    @Volatile
    private var logSentSeq = 0L
    private val logFlushScheduled = AtomicBoolean(false)

    fun start() {
        if (!running.compareAndSet(false, true)) return
        GatewayState.remoteSink = { requestLogFlush() }
        connectNow()
        heartbeatJob = scope.launch(Dispatchers.IO) {
            while (isActive && running.get()) {
                delay(35_000L)
                GatewayState.markAlive(context)
                if (connected) {
                    sendHeartbeat()
                    flushOfflineQueue()
                }
            }
        }
    }

    fun stop() {
        GatewayState.remoteSink = null
        running.set(false)
        connected = false
        reconnectJob?.cancel()
        heartbeatJob?.cancel()
        webSocket?.close(1000, "Service stopped")
        webSocket = null
        GatewayState.setStatus(GatewayState.Status.STOPPED, "Stopped")
    }

    fun onNetworkAvailable() {
        if (running.get() && !connected) {
            backoffMs = 1000L
            reconnectJob?.cancel()
            connectNow()
        }
    }

    /** Streams the activity log to the dashboard, batching lines logged within 300 ms. */
    private fun requestLogFlush() {
        if (!connected || !logFlushScheduled.compareAndSet(false, true)) return
        scope.launch(Dispatchers.IO) {
            delay(300L)
            logFlushScheduled.set(false)
            flushLogs()
        }
    }

    @Synchronized
    private fun flushLogs() {
        while (connected) {
            val ws = webSocket ?: return
            val batch = GatewayState.remoteBatch(logSentSeq, 200)
            if (batch.isEmpty()) return
            val entries = JSONArray()
            for (e in batch) {
                entries.put(JSONObject().apply {
                    put("seq", e.seq)
                    put("ts", e.ts)
                    put("text", e.text)
                })
            }
            val frame = JSONObject().apply {
                put("type", "log")
                put("boot", GatewayState.logBootId)
                put("entries", entries)
            }
            if (!ws.send(frame.toString())) return
            logSentSeq = batch.last().seq
        }
    }

    fun flushOfflineQueue() {
        val ws = webSocket ?: return
        if (!connected) return
        scope.launch(Dispatchers.IO) {
            val db = OfflineQueueDb.get(context)
            val frames = db.listPendingFrames(50)
            for (f in frames) {
                val sent = ws.send(f.payloadJson)
                if (!sent) break
                // message_status frames are one-way; sms_received frames wait for explicit dashboard "ack"
                if (f.kind == "message_status") {
                    db.removeFrame(f.uid)
                }
            }
        }
    }

    private fun connectNow() {
        if (!running.get()) return
        val prefs = Prefs(context)
        if (!prefs.isConfigured()) {
            GatewayState.setStatus(GatewayState.Status.ERROR, "Enter Dashboard URL & Token")
            return
        }

        val wsUrl = buildWsUrl(prefs.dashboardUrl)
        if (wsUrl == null) {
            GatewayState.setStatus(GatewayState.Status.ERROR, "Invalid Dashboard URL")
            GatewayState.log("Invalid Dashboard URL: ${prefs.dashboardUrl}")
            return
        }

        GatewayState.setStatus(GatewayState.Status.CONNECTING, "Connecting…")
        webSocket?.cancel()

        val request = Request.Builder()
            .url(wsUrl)
            .header("Authorization", "Bearer ${prefs.phoneToken}")
            .header("User-Agent", "CellularBox-Android/${BuildConfig.VERSION_NAME}")
            .build()

        webSocket = httpClient.newWebSocket(request, ListenerImpl())
    }

    private fun scheduleReconnect(reason: String) {
        if (!running.get()) return
        connected = false
        val wait = backoffMs
        backoffMs = minOf(backoffMs * 2, 30_000L)
        GatewayState.setStatus(GatewayState.Status.CONNECTING, "Reconnecting (${wait / 1000}s)…")
        GatewayState.log(
            "Disconnected ($reason) — retry in ${wait / 1000}s [${com.finnfreitag.cellularbox.service.NetDiag.describe(context)}]"
        )
        if (!hasActiveNetwork()) onNoNetwork?.invoke()
        reconnectJob?.cancel()
        reconnectJob = scope.launch(Dispatchers.IO) {
            delay(wait)
            if (running.get()) {
                connectNow()
            }
        }
    }

    private inner class ListenerImpl : WebSocketListener() {
        override fun onOpen(webSocket: WebSocket, response: Response) {
            if (!running.get()) {
                webSocket.close(1000, "Stopped")
                return
            }
            connected = true
            backoffMs = 1500L
            logSentSeq = 0L
            GatewayState.setStatus(GatewayState.Status.ONLINE, "Online")
            GatewayState.log("Connected to dashboard")
            sendHello(webSocket)
            flushOfflineQueue()
            scope.launch(Dispatchers.IO) { flushLogs() }
        }

        override fun onMessage(webSocket: WebSocket, text: String) {
            withBriefWakeLock {
                handleServerFrame(webSocket, text)
            }
        }

        override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
            webSocket.close(code, reason)
        }

        override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
            if (this@DashboardClient.webSocket === webSocket) {
                scheduleReconnect(reason.ifBlank { "code $code" })
            }
        }

        override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
            if (this@DashboardClient.webSocket === webSocket) {
                val codeInfo = response?.code?.let { "HTTP $it" } ?: (t.message ?: t.javaClass.simpleName)
                if (response?.code == 401) {
                    GatewayState.setStatus(GatewayState.Status.ERROR, "Invalid Phone Token (401)")
                    GatewayState.log("Authentication rejected (401) — check Phone Access Token")
                }
                scheduleReconnect(codeInfo)
            }
        }
    }

    private fun sendHello(ws: WebSocket) {
        val prefs = Prefs(context)
        val t = SimHelper.collectTelemetry(context, prefs)
        val caps = JSONArray().apply {
            put("sms")
            put("mms")
            put("ussd")
        }
        val hello = JSONObject().apply {
            put("type", "hello")
            put("phone_number", t.phoneNumber)
            put("carrier", t.carrier)
            put("device_model", t.deviceModel)
            put("android_version", t.androidVersion)
            put("app_version", BuildConfig.VERSION_NAME)
            put("sim_slot", t.simSlot)
            put("battery_pct", t.batteryPct)
            put("signal_dbm", t.signalDbm)
            put("capabilities", caps)
        }
        ws.send(hello.toString())
    }

    private fun sendHeartbeat() {
        val ws = webSocket ?: return
        val prefs = Prefs(context)
        val t = SimHelper.collectTelemetry(context, prefs)
        val hb = JSONObject().apply {
            put("type", "heartbeat")
            put("battery_pct", t.batteryPct)
            put("signal_dbm", t.signalDbm)
        }
        ws.send(hb.toString())
    }

    private fun handleServerFrame(ws: WebSocket, rawText: String) {
        val obj = try {
            JSONObject(rawText)
        } catch (_: Exception) {
            return
        }
        when (obj.optString("type")) {
            "welcome" -> {
                val eff = obj.optString("effective_number")
                if (eff.isNotBlank()) {
                    GatewayState.setStatus(GatewayState.Status.ONLINE, "Online ($eff)")
                }
            }

            "hello_ack" -> {
                val eff = obj.optString("effective_number")
                if (eff.isNotBlank()) {
                    GatewayState.setStatus(GatewayState.Status.ONLINE, "Online ($eff)")
                }
            }

            "log_ack" -> {
                if (obj.optString("boot") == GatewayState.logBootId) {
                    GatewayState.remoteAck(obj.optLong("seq"))
                }
            }

            "ack" -> {
                val uid = obj.optString("uid")
                if (uid.isNotBlank()) {
                    OfflineQueueDb.get(context).removeFrame(uid)
                }
            }

            "send_sms" -> {
                val msgId = obj.optString("message_id")
                val to = obj.optString("to")
                val body = obj.optString("body")
                if (msgId.isBlank() || to.isBlank()) return
                if (!markOutboundHandled(msgId)) {
                    GatewayState.log("Skipping already-sent SMS $msgId (re-pushed after reconnect)")
                    return
                }
                val prefs = Prefs(context)
                SmsSender.sendSms(context, prefs, msgId, to, body) { errText ->
                    ws.send(
                        JSONObject().apply {
                            put("type", "message_status")
                            put("message_id", msgId)
                            put("status", "failed")
                            put("error", errText)
                        }.toString()
                    )
                }
            }

            "send_mms" -> {
                val msgId = obj.optString("message_id")
                val to = obj.optString("to")
                val subject = obj.optString("subject")
                val body = obj.optString("body")
                val attsArr = obj.optJSONArray("attachments")
                val refs = mutableListOf<MmsSender.OutboundAttachmentRef>()
                if (attsArr != null) {
                    for (i in 0 until attsArr.length()) {
                        val a = attsArr.optJSONObject(i) ?: continue
                        refs.add(
                            MmsSender.OutboundAttachmentRef(
                                id = a.optString("id"),
                                filename = a.optString("filename"),
                                contentType = a.optString("content_type"),
                                downloadUrl = a.optString("download_url")
                            )
                        )
                    }
                }
                if (msgId.isBlank() || to.isBlank()) return
                if (!markOutboundHandled(msgId)) {
                    GatewayState.log("Skipping already-sent MMS $msgId (re-pushed after reconnect)")
                    return
                }
                val prefs = Prefs(context)
                scope.launch(Dispatchers.IO) {
                    MmsSender.sendMms(context, httpClient, prefs, msgId, to, subject, body, refs) { errText ->
                        ws.send(
                            JSONObject().apply {
                                put("type", "message_status")
                                put("message_id", msgId)
                                put("status", "failed")
                                put("error", errText)
                            }.toString()
                        )
                    }
                }
            }

            "run_ussd" -> {
                val reqId = obj.optString("request_id")
                val code = obj.optString("code")
                val prefs = Prefs(context)
                UssdRunner.execute(context, prefs, reqId, code) { rawReply, errText ->
                    ws.send(
                        JSONObject().apply {
                            put("type", "ussd_result")
                            put("request_id", reqId)
                            put("raw", rawReply)
                            put("error", errText)
                        }.toString()
                    )
                }
            }
        }
    }

    /**
     * The dashboard re-pushes every message still in "queued"/"dispatched" state whenever the phone
     * reconnects (its status report may not have arrived yet). Remember recently handled message IDs
     * so a flaky connection never sends the same SMS/MMS twice. Returns false if already handled.
     */
    @Synchronized
    private fun markOutboundHandled(messageId: String): Boolean {
        val sp = context.getSharedPreferences("cellularbox_outbound", Context.MODE_PRIVATE)
        val recent = sp.getString("handled_ids", "").orEmpty()
            .split(',').filter { it.isNotBlank() }
        if (messageId in recent) return false
        val updated = (recent + messageId).takeLast(500)
        sp.edit().putString("handled_ids", updated.joinToString(",")).commit()
        return true
    }

    @Suppress("DEPRECATION")
    private fun hasActiveNetwork(): Boolean = try {
        (context.getSystemService(Context.CONNECTIVITY_SERVICE) as? android.net.ConnectivityManager)
            ?.activeNetworkInfo?.isConnected == true
    } catch (_: Exception) {
        true
    }

    private fun buildWsUrl(baseUrl: String): String? {
        val clean = baseUrl.trim().trimEnd('/')
        return when {
            clean.startsWith("https://", ignoreCase = true) ->
                "wss://" + clean.substring("https://".length) + "/api/phone/ws"
            clean.startsWith("http://", ignoreCase = true) ->
                "ws://" + clean.substring("http://".length) + "/api/phone/ws"
            else -> null
        }
    }

    private inline fun withBriefWakeLock(block: () -> Unit) {
        val pm = context.getSystemService(Context.POWER_SERVICE) as? PowerManager
        val wl = pm?.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "CellularBox:Dispatch")
        try {
            wl?.acquire(15_000L)
            block()
        } finally {
            try {
                if (wl?.isHeld == true) wl.release()
            } catch (_: Exception) {
            }
        }
    }
}

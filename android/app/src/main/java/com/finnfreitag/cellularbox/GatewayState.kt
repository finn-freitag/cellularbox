package com.finnfreitag.cellularbox

import android.content.Context
import android.os.Handler
import android.os.Looper
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.util.UUID
import java.util.concurrent.CopyOnWriteArrayList

object GatewayState {
    enum class Status {
        STOPPED,
        CONNECTING,
        ONLINE,
        ERROR
    }

    interface Listener {
        fun onStateChanged(status: Status, detail: String)
        fun onLogUpdated(logText: String)
    }

    private val mainHandler = Handler(Looper.getMainLooper())
    private val listeners = CopyOnWriteArrayList<Listener>()
    private val logLines = ArrayDeque<String>(80)
    private val timeFmt = SimpleDateFormat("HH:mm:ss", Locale.US)

    /** One log line waiting to be streamed to the dashboard. */
    class RemoteEntry(val seq: Long, val ts: Long, val text: String)

    /** Identifies this app process so the dashboard can de-duplicate re-sent log lines. */
    val logBootId: String = UUID.randomUUID().toString().substring(0, 8)
    private var nextLogSeq = 1L
    private val remotePending = ArrayDeque<RemoteEntry>()
    private const val REMOTE_MAX = 1500

    /** Called (on the logging thread) whenever a new line is waiting to be streamed. */
    @Volatile
    var remoteSink: (() -> Unit)? = null

    @Volatile
    var status: Status = Status.STOPPED
        private set

    @Volatile
    var detail: String = "Stopped"
        private set

    fun setStatus(newStatus: Status, newDetail: String) {
        status = newStatus
        detail = newDetail
        mainHandler.post {
            for (l in listeners) {
                l.onStateChanged(newStatus, newDetail)
            }
        }
    }

    @Synchronized
    fun log(message: String) {
        val stamp = synchronized(timeFmt) { timeFmt.format(Date()) }
        if (logLines.size >= 80) {
            logLines.removeFirst()
        }
        logLines.addLast("[$stamp] $message")
        if (remotePending.size >= REMOTE_MAX) {
            remotePending.removeFirst()
        }
        remotePending.addLast(RemoteEntry(nextLogSeq++, System.currentTimeMillis(), message))
        persistPending()
        remoteSink?.invoke()
        val snapshot = logLines.asReversed().joinToString("\n")
        mainHandler.post {
            for (l in listeners) {
                l.onLogUpdated(snapshot)
            }
        }
    }

    @Synchronized
    fun clearLogs() {
        logLines.clear()
        log("Log cleared.")
    }

    @Synchronized
    fun currentLogText(): String {
        return if (logLines.isEmpty()) "Ready." else logLines.asReversed().joinToString("\n")
    }

    /** Lines not yet acknowledged by the dashboard with seq > [afterSeq], oldest first. */
    @Synchronized
    fun remoteBatch(afterSeq: Long, max: Int): List<RemoteEntry> {
        return remotePending.asSequence().filter { it.seq > afterSeq }.take(max).toList()
    }

    /** Drops every streamed line up to and including [seq] after the dashboard stored it. */
    @Synchronized
    fun remoteAck(seq: Long) {
        var changed = false
        while (remotePending.isNotEmpty() && remotePending.first().seq <= seq) {
            remotePending.removeFirst()
            changed = true
        }
        if (changed) persistPending()
    }

    // --- Survive crashes and kills: unsent lines are kept on disk until the dashboard has them. ---

    private var pendingFile: File? = null

    /** Loads lines a previous process logged but never got to stream (e.g. right before a crash). */
    @Synchronized
    fun init(context: Context) {
        val f = File(context.filesDir, "pending_log.json")
        pendingFile = f
        try {
            if (f.exists()) {
                val arr = JSONArray(f.readText())
                for (i in 0 until arr.length()) {
                    val o = arr.optJSONObject(i) ?: continue
                    remotePending.addLast(
                        RemoteEntry(nextLogSeq++, o.optLong("ts"), "[previous run] " + o.optString("text"))
                    )
                }
            }
        } catch (_: Exception) {
        }
        persistPending()
    }

    private fun persistPending() {
        val f = pendingFile ?: return
        try {
            if (remotePending.isEmpty()) {
                if (f.exists()) f.delete()
                return
            }
            val arr = JSONArray()
            for (e in remotePending) {
                arr.put(JSONObject().apply {
                    put("ts", e.ts)
                    put("text", e.text.removePrefix("[previous run] "))
                })
            }
            val tmp = File(f.path + ".tmp")
            tmp.writeText(arr.toString())
            tmp.renameTo(f)
        } catch (_: Exception) {
        }
    }

    private fun runPrefs(context: Context) =
        context.applicationContext.getSharedPreferences("cellularbox_run", Context.MODE_PRIVATE)

    fun markAlive(context: Context) {
        runPrefs(context).edit().putLong("alive_at", System.currentTimeMillis()).apply()
    }

    fun markCleanStop(context: Context) {
        runPrefs(context).edit().putBoolean("clean_stop", true).commit()
    }

    /** Logs if the previous gateway process ended without being stopped (crash, kill, reboot). */
    fun reportPreviousRun(context: Context) {
        val sp = runPrefs(context)
        val aliveAt = sp.getLong("alive_at", 0L)
        if (aliveAt > 0 && !sp.getBoolean("clean_stop", false)) {
            val stamp = synchronized(timeFmt) { timeFmt.format(Date(aliveAt)) }
            log("Previous gateway process ended without a stop (last alive $stamp) — crash, killed by Android, or reboot")
        }
        sp.edit().putBoolean("clean_stop", false).putLong("alive_at", System.currentTimeMillis()).apply()
    }

    fun addListener(l: Listener) {
        listeners.addIfAbsent(l)
        l.onStateChanged(status, detail)
        l.onLogUpdated(currentLogText())
    }

    fun removeListener(l: Listener) {
        listeners.remove(l)
    }
}

package com.finnfreitag.cellularbox

import android.os.Handler
import android.os.Looper
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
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

    fun addListener(l: Listener) {
        listeners.addIfAbsent(l)
        l.onStateChanged(status, detail)
        l.onLogUpdated(currentLogText())
    }

    fun removeListener(l: Listener) {
        listeners.remove(l)
    }
}

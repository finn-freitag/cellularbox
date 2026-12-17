package com.finnfreitag.cellularbox.service

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.ServiceInfo
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.net.wifi.WifiManager
import android.os.Build
import android.os.IBinder
import android.os.PowerManager
import androidx.core.app.NotificationCompat
import com.finnfreitag.cellularbox.GatewayState
import com.finnfreitag.cellularbox.MainActivity
import com.finnfreitag.cellularbox.R
import com.finnfreitag.cellularbox.config.Prefs
import com.finnfreitag.cellularbox.net.DashboardClient
import com.finnfreitag.cellularbox.net.TlsCompat
import com.finnfreitag.cellularbox.telephony.MmsObserver
import android.net.NetworkInfo
import kotlinx.coroutines.CoroutineExceptionHandler
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

class GatewayService : Service(), GatewayState.Listener {

    // A failing background task must never take the whole gateway process down with it.
    private val serviceScope = CoroutineScope(
        SupervisorJob() + Dispatchers.Main + CoroutineExceptionHandler { _, e ->
            GatewayState.log("Internal error (gateway kept running): ${e.javaClass.simpleName}: ${e.message}")
        }
    )
    private var client: DashboardClient? = null
    private var mmsObserver: MmsObserver? = null
    private var wakeLock: PowerManager.WakeLock? = null
    private var wifiLock: WifiManager.WifiLock? = null

    private val connectivityReceiver = object : BroadcastReceiver() {
        @Suppress("DEPRECATION")
        override fun onReceive(context: Context, intent: Intent?) {
            val cm = context.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager
            val active = cm?.activeNetworkInfo
            if (active?.isConnected == true) {
                client?.onNetworkAvailable()
                client?.flushOfflineQueue()
                mmsObserver?.sweepNow()
            }
        }
    }

    // Fires as soon as any internet-capable network appears, even while in the background,
    // so the gateway reconnects immediately instead of waiting for the retry backoff.
    private val networkCallback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) {
            serviceScope.launch {
                client?.onNetworkAvailable()
                client?.flushOfflineQueue()
            }
        }

        override fun onLost(network: Network) {
            GatewayState.log(
                "Network lost [${NetDiag.describe(this@GatewayService)}] [${NetDiag.describeRadio(this@GatewayService)}]"
            )
            serviceScope.launch { startWifiRecovery() }
        }
    }

    // Shows in the log whether Android manages to bring up the carrier's MMS connection.
    private val mmsNetworkCallback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) {
            GatewayState.log("Carrier MMS connection up")
        }

        override fun onLost(network: Network) {
            GatewayState.log("Carrier MMS connection closed")
        }
    }

    // Logs every Wi-Fi state transition (enabled/disabled, associating, disconnected, ...).
    private var lastWifiState = ""
    private val wifiReceiver = object : BroadcastReceiver() {
        @Suppress("DEPRECATION")
        override fun onReceive(context: Context, intent: Intent?) {
            val state = when (intent?.action) {
                WifiManager.WIFI_STATE_CHANGED_ACTION -> when (intent.getIntExtra(WifiManager.EXTRA_WIFI_STATE, -1)) {
                    WifiManager.WIFI_STATE_DISABLED -> "radio disabled"
                    WifiManager.WIFI_STATE_DISABLING -> "radio disabling"
                    WifiManager.WIFI_STATE_ENABLED -> "radio enabled"
                    WifiManager.WIFI_STATE_ENABLING -> "radio enabling"
                    else -> return
                }
                WifiManager.NETWORK_STATE_CHANGED_ACTION -> {
                    val info = intent.getParcelableExtra<NetworkInfo>(WifiManager.EXTRA_NETWORK_INFO) ?: return
                    info.detailedState?.name ?: return
                }
                else -> return
            }
            if (state == lastWifiState) return
            lastWifiState = state
            GatewayState.log("Wi-Fi $state")
        }
    }

    /**
     * Some old phones (seen on an LG H340n / Android 6) drop Wi-Fi while the screen is off and only
     * re-associate once the screen turns on. While no network is available, actively ask the Wi-Fi
     * stack to reconnect and rescan so the gateway comes back without anyone touching the phone.
     */
    private var wifiRecoveryJob: Job? = null

    @Suppress("DEPRECATION")
    fun startWifiRecovery() {
        if (wifiRecoveryJob?.isActive == true) return
        val wm = applicationContext.getSystemService(Context.WIFI_SERVICE) as? WifiManager ?: return
        val cm = getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager ?: return
        wifiRecoveryJob = serviceScope.launch {
            val started = System.currentTimeMillis()
            delay(3_000L)
            var round = 0
            while (System.currentTimeMillis() - started < 10 * 60_000L) {
                val online = try {
                    cm.activeNetworkInfo?.isConnected == true
                } catch (_: Exception) {
                    false
                }
                if (online) {
                    if (round > 0) {
                        GatewayState.log("Network back after ${(System.currentTimeMillis() - started) / 1000}s of Wi-Fi recovery")
                    }
                    return@launch
                }
                val wifiOn = try {
                    wm.isWifiEnabled
                } catch (e: Exception) {
                    GatewayState.log("Wi-Fi recovery unavailable: ${e.message}")
                    return@launch
                }
                if (!wifiOn) return@launch
                if (round == 0) {
                    GatewayState.log("No network — forcing Wi-Fi reconnect [${NetDiag.describeRadio(this@GatewayService)}]")
                }
                try {
                    if (round % 3 == 0) wm.startScan()
                    wm.reconnect()
                } catch (e: Exception) {
                    GatewayState.log("Wi-Fi reconnect failed: ${e.message}")
                    return@launch
                }
                round++
                delay(if (round < 12) 5_000L else 15_000L)
            }
            GatewayState.log("Wi-Fi recovery gave up after 10 min [${NetDiag.describeRadio(this@GatewayService)}]")
        }
    }

    // Logs screen and Doze transitions so the activity log shows what cut the connection.
    private val powerReceiver = object : BroadcastReceiver() {
        override fun onReceive(context: Context, intent: Intent?) {
            val what = when (intent?.action) {
                Intent.ACTION_SCREEN_OFF -> "Screen off"
                Intent.ACTION_SCREEN_ON -> "Screen on"
                "android.os.action.DEVICE_IDLE_MODE_CHANGED" -> "Doze state changed"
                "android.os.action.POWER_SAVE_MODE_CHANGED" -> "Power saver changed"
                else -> return
            }
            GatewayState.log("$what [${NetDiag.describe(context)}]")
            if (intent?.action == Intent.ACTION_SCREEN_ON) {
                client?.onNetworkAvailable()
            }
        }
    }

    override fun onCreate() {
        super.onCreate()
        ensureNotificationChannel()
        startInForeground("Starting CellularBox…")
        acquireKeepAwakeLocks()

        val http = TlsCompat.buildHttpClient(this)
        val dashClient = DashboardClient(this, serviceScope, http)
        client = dashClient

        val obs = MmsObserver(this, serviceScope, http)
        obs.register()
        mmsObserver = obs

        GatewayState.addListener(this)

        @Suppress("DEPRECATION")
        registerReceiver(connectivityReceiver, IntentFilter(ConnectivityManager.CONNECTIVITY_ACTION))
        registerReceiver(wifiReceiver, IntentFilter().apply {
            addAction(WifiManager.WIFI_STATE_CHANGED_ACTION)
            addAction(WifiManager.NETWORK_STATE_CHANGED_ACTION)
        })
        GatewayState.log("Gateway started [${NetDiag.describe(this)}] [${NetDiag.describeRadio(this)}]")
        GatewayState.reportPreviousRun(this)
        registerReceiver(powerReceiver, IntentFilter().apply {
            addAction(Intent.ACTION_SCREEN_OFF)
            addAction(Intent.ACTION_SCREEN_ON)
            addAction("android.os.action.DEVICE_IDLE_MODE_CHANGED")
            addAction("android.os.action.POWER_SAVE_MODE_CHANGED")
        })
        try {
            val cm = getSystemService(Context.CONNECTIVITY_SERVICE) as ConnectivityManager
            cm.registerNetworkCallback(
                NetworkRequest.Builder().addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET).build(),
                networkCallback
            )
            cm.registerNetworkCallback(
                NetworkRequest.Builder()
                    .addTransportType(NetworkCapabilities.TRANSPORT_CELLULAR)
                    .addCapability(NetworkCapabilities.NET_CAPABILITY_MMS)
                    .removeCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
                    .build(),
                mmsNetworkCallback
            )
        } catch (e: Exception) {
            GatewayState.log("Network callback unavailable: ${e.message}")
        }

        dashClient.onNoNetwork = { serviceScope.launch { startWifiRecovery() } }
        dashClient.start()
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            ACTION_STOP -> {
                GatewayState.markCleanStop(this)
                Prefs(this).serviceEnabled = false
                stopSelf()
                return START_NOT_STICKY
            }

            ACTION_FLUSH -> {
                client?.flushOfflineQueue()
            }

            ACTION_SWEEP_MMS -> {
                serviceScope.launch {
                    for (waitMs in listOf(2_500L, 8_000L, 20_000L)) {
                        delay(waitMs)
                        mmsObserver?.sweepNow()
                    }
                }
            }
        }
        return START_STICKY
    }

    override fun onDestroy() {
        GatewayState.removeListener(this)
        try {
            unregisterReceiver(connectivityReceiver)
        } catch (_: Exception) {
        }
        try {
            unregisterReceiver(wifiReceiver)
        } catch (_: Exception) {
        }
        try {
            unregisterReceiver(powerReceiver)
        } catch (_: Exception) {
        }
        try {
            (getSystemService(Context.CONNECTIVITY_SERVICE) as ConnectivityManager)
                .unregisterNetworkCallback(networkCallback)
        } catch (_: Exception) {
        }
        try {
            (getSystemService(Context.CONNECTIVITY_SERVICE) as ConnectivityManager)
                .unregisterNetworkCallback(mmsNetworkCallback)
        } catch (_: Exception) {
        }
        mmsObserver?.unregister()
        client?.stop()
        serviceScope.cancel()
        releaseKeepAwakeLocks()
        super.onDestroy()
    }

    override fun onBind(intent: Intent?): IBinder? = null

    /**
     * A gateway phone must react to dashboard pushes within seconds while the screen is off.
     * Without a partial wake lock the CPU suspends, the WebSocket goes stale and queued SMS are
     * only sent once the user opens the app. The Wi-Fi lock keeps the radio from entering
     * power-save modes that drop incoming packets. Both are held for as long as the service runs.
     */
    @Suppress("DEPRECATION")
    private fun acquireKeepAwakeLocks() {
        try {
            val pm = getSystemService(Context.POWER_SERVICE) as? PowerManager
            wakeLock = pm?.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "CellularBox:Gateway")?.apply {
                setReferenceCounted(false)
                acquire()
            }
        } catch (e: Exception) {
            GatewayState.log("Wake lock unavailable: ${e.message}")
        }
        try {
            val wm = applicationContext.getSystemService(Context.WIFI_SERVICE) as? WifiManager
            wifiLock = wm?.createWifiLock(WifiManager.WIFI_MODE_FULL_HIGH_PERF, "CellularBox:Gateway")?.apply {
                setReferenceCounted(false)
                acquire()
            }
        } catch (e: Exception) {
            GatewayState.log("Wi-Fi lock unavailable: ${e.message}")
        }
    }

    private fun releaseKeepAwakeLocks() {
        try {
            if (wakeLock?.isHeld == true) wakeLock?.release()
        } catch (_: Exception) {
        }
        try {
            if (wifiLock?.isHeld == true) wifiLock?.release()
        } catch (_: Exception) {
        }
        wakeLock = null
        wifiLock = null
    }

    override fun onStateChanged(status: GatewayState.Status, detail: String) {
        val nm = getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager
        nm?.notify(NOTIF_ID, buildNotification(detail))
    }

    override fun onLogUpdated(logText: String) = Unit

    private fun startInForeground(text: String) {
        val notif = buildNotification(text)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            startForeground(NOTIF_ID, notif, ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC)
        } else {
            startForeground(NOTIF_ID, notif)
        }
    }

    private fun ensureNotificationChannel() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val channel = NotificationChannel(
                CHANNEL_ID,
                "CellularBox Gateway",
                NotificationManager.IMPORTANCE_LOW
            ).apply {
                description = "Persistent connection to your CellularBox dashboard"
                setShowBadge(false)
            }
            val nm = getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager
            nm?.createNotificationChannel(channel)
        }
    }

    private fun buildNotification(statusText: String): Notification {
        val openFlags = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        } else {
            PendingIntent.FLAG_UPDATE_CURRENT
        }
        val openPi = PendingIntent.getActivity(
            this,
            0,
            Intent(this, MainActivity::class.java),
            openFlags
        )
        return NotificationCompat.Builder(this, CHANNEL_ID)
            .setSmallIcon(R.drawable.ic_stat_cellularbox)
            .setContentTitle("CellularBox Gateway")
            .setContentText(statusText)
            .setContentIntent(openPi)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setPriority(NotificationCompat.PRIORITY_LOW)
            .build()
    }

    companion object {
        private const val CHANNEL_ID = "cellularbox_gateway"
        private const val NOTIF_ID = 1001

        const val ACTION_START = "com.finnfreitag.cellularbox.START"
        const val ACTION_STOP = "com.finnfreitag.cellularbox.STOP"
        const val ACTION_FLUSH = "com.finnfreitag.cellularbox.FLUSH"
        const val ACTION_SWEEP_MMS = "com.finnfreitag.cellularbox.SWEEP_MMS"

        fun start(context: Context) {
            val intent = Intent(context, GatewayService::class.java).apply {
                action = ACTION_START
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                context.startForegroundService(intent)
            } else {
                context.startService(intent)
            }
        }

        fun stop(context: Context) {
            GatewayState.markCleanStop(context)
            context.stopService(Intent(context, GatewayService::class.java))
            GatewayState.setStatus(GatewayState.Status.STOPPED, "Stopped")
        }

        fun nudgeFlush(context: Context) {
            if (!Prefs(context).serviceEnabled) return
            val intent = Intent(context, GatewayService::class.java).apply {
                action = ACTION_FLUSH
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                context.startForegroundService(intent)
            } else {
                context.startService(intent)
            }
        }

        fun nudgeMmsSweep(context: Context) {
            if (!Prefs(context).serviceEnabled) return
            val intent = Intent(context, GatewayService::class.java).apply {
                action = ACTION_SWEEP_MMS
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                context.startForegroundService(intent)
            } else {
                context.startService(intent)
            }
        }
    }
}

package com.finnfreitag.cellularbox.net

import android.content.Context
import com.finnfreitag.cellularbox.R
import okhttp3.OkHttpClient
import java.security.KeyStore
import java.security.SecureRandom
import java.security.cert.CertificateException
import java.security.cert.CertificateFactory
import java.security.cert.X509Certificate
import java.util.concurrent.TimeUnit
import javax.net.ssl.SSLContext
import javax.net.ssl.TrustManagerFactory
import javax.net.ssl.X509TrustManager

/**
 * Android 6.0 (API 23) ships an outdated 2015 system CA store that lacks Let's Encrypt's
 * ISRG Root X1 & ISRG Root X2 root certificates. TlsCompat builds a composite X509TrustManager
 * combining the device's system TrustManager with bundled ISRG Root X1 & X2 CAs so HTTPS/WSS
 * connections to Let's Encrypt VPS dashboards work out-of-the-box on stock Android 6.0+.
 */
object TlsCompat {

    fun buildHttpClient(context: Context): OkHttpClient {
        val builder = OkHttpClient.Builder()
            .connectTimeout(15, TimeUnit.SECONDS)
            .readTimeout(60, TimeUnit.SECONDS)
            .writeTimeout(60, TimeUnit.SECONDS)
            .pingInterval(25, TimeUnit.SECONDS)
            .retryOnConnectionFailure(true)

        try {
            val systemTm = defaultTrustManager(null)
            val extraKs = KeyStore.getInstance(KeyStore.getDefaultType()).apply {
                load(null, null)
            }
            val cf = CertificateFactory.getInstance("X.509")
            context.resources.openRawResource(R.raw.isrg_root_x1).use { ins ->
                val cert = cf.generateCertificate(ins) as X509Certificate
                extraKs.setCertificateEntry("isrg_root_x1", cert)
            }
            context.resources.openRawResource(R.raw.isrg_root_x2).use { ins ->
                val cert = cf.generateCertificate(ins) as X509Certificate
                extraKs.setCertificateEntry("isrg_root_x2", cert)
            }
            val extraTm = defaultTrustManager(extraKs)

            val composite = object : X509TrustManager {
                override fun checkClientTrusted(chain: Array<X509Certificate>, authType: String) {
                    systemTm.checkClientTrusted(chain, authType)
                }

                override fun checkServerTrusted(chain: Array<X509Certificate>, authType: String) {
                    try {
                        systemTm.checkServerTrusted(chain, authType)
                    } catch (e: CertificateException) {
                        extraTm.checkServerTrusted(chain, authType)
                    }
                }

                override fun getAcceptedIssuers(): Array<X509Certificate> {
                    return systemTm.acceptedIssuers + extraTm.acceptedIssuers
                }
            }

            val sslContext = SSLContext.getInstance("TLSv1.2")
            sslContext.init(null, arrayOf(composite), SecureRandom())
            builder.sslSocketFactory(sslContext.socketFactory, composite)
        } catch (_: Exception) {
            // Fall back to default OkHttp TLS stack if custom KeyStore init fails
        }

        return builder.build()
    }

    private fun defaultTrustManager(ks: KeyStore?): X509TrustManager {
        val tmf = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm())
        tmf.init(ks)
        return tmf.trustManagers.filterIsInstance<X509TrustManager>().first()
    }
}

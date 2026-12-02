package dev.mygo

import android.Manifest
import android.app.AlarmManager
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import org.json.JSONArray
import org.json.JSONObject

internal object TodayAlarmStore {
    private const val PREFS_NAME = "today_alarms"
    private const val KEY_ENABLED = "enabled"
    private const val KEY_REMINDERS = "reminders_json"
    private const val KEY_FIRED = "fired_ids"
    private const val CHANNEL_ID = "today_reminders"
    private const val ACTION_FIRE_ALARM = "dev.mygo.today.FIRE_ALARM"
    private const val MAX_LATE_MS = 30L * 60L * 1000L
    private const val MAX_FIRED_CACHE = 400

    private fun prefs(context: Context) =
        context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

    private fun ensureChannel(context: Context, nm: NotificationManager) {
        val ch = NotificationChannel(
            CHANNEL_ID,
            "日程与排不开提醒",
            NotificationManager.IMPORTANCE_HIGH,
        ).apply {
            description = "课程提醒、作业截止与排不开冲突通知"
        }
        nm.createNotificationChannel(ch)
    }

    private fun hasNotifyPermission(context: Context): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) return true
        return context.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) ==
            PackageManager.PERMISSION_GRANTED
    }

    private fun loadFiredSet(context: Context): LinkedHashSet<String> {
        val raw = prefs(context).getString(KEY_FIRED, "[]") ?: "[]"
        val out = LinkedHashSet<String>()
        val arr = runCatching { JSONArray(raw) }.getOrNull() ?: return out
        for (i in 0 until arr.length()) {
            val id = arr.optString(i)
            if (id.isNotEmpty()) out.add(id)
        }
        return out
    }

    private fun saveFiredID(context: Context, id: String) {
        if (id.isEmpty()) return
        val set = loadFiredSet(context)
        set.remove(id)
        set.add(id)
        while (set.size > MAX_FIRED_CACHE) {
            val first = set.firstOrNull() ?: break
            set.remove(first)
        }
        val arr = JSONArray()
        for (item in set) arr.put(item)
        prefs(context).edit().putString(KEY_FIRED, arr.toString()).apply()
    }

    private fun buildAlarmPendingIntent(
        context: Context,
        id: String,
        title: String,
        body: String,
        flags: Int,
    ): PendingIntent? {
        val intent = Intent(context.applicationContext, TodayAlarmReceiver::class.java).apply {
            action = ACTION_FIRE_ALARM
            data = Uri.parse("today://reminder/${Uri.encode(id)}")
            putExtra("id", id)
            putExtra("title", title)
            putExtra("body", body)
        }
        return PendingIntent.getBroadcast(context.applicationContext, id.hashCode(), intent, flags)
    }

    private fun scheduleExact(context: Context, id: String, triggerAt: Long, title: String, body: String) {
        val am = context.getSystemService(AlarmManager::class.java) ?: return
        val pi = buildAlarmPendingIntent(
            context,
            id,
            title,
            body,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        ) ?: return
        am.setExactAndAllowWhileIdle(AlarmManager.RTC_WAKEUP, triggerAt, pi)
    }

    fun showNotification(context: Context, id: String, title: String, body: String) {
        if (!hasNotifyPermission(context)) return
        val appCtx = context.applicationContext
        val nm = appCtx.getSystemService(NotificationManager::class.java) ?: return
        ensureChannel(appCtx, nm)

        val builder = Notification.Builder(appCtx, CHANNEL_ID)
            .setSmallIcon(android.R.drawable.ic_dialog_info)
            .setContentTitle(title)
            .setContentText(body)
            .setStyle(Notification.BigTextStyle().bigText(body))
            .setAutoCancel(true)

        appCtx.packageManager.getLaunchIntentForPackage(appCtx.packageName)?.let { launch ->
            val pi = PendingIntent.getActivity(
                appCtx,
                0,
                launch,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )
            builder.setContentIntent(pi)
        }

        nm.notify(id.hashCode(), builder.build())
        saveFiredID(appCtx, id)
    }

    fun syncAlarms(context: Context, enabled: Boolean, reminders: JSONArray) {
        val appCtx = context.applicationContext
        val am = appCtx.getSystemService(AlarmManager::class.java)
        val oldRaw = prefs(appCtx).getString(KEY_REMINDERS, "[]") ?: "[]"
        val oldArr = runCatching { JSONArray(oldRaw) }.getOrNull()
        if (oldArr != null && am != null) {
            for (i in 0 until oldArr.length()) {
                val obj = oldArr.optJSONObject(i) ?: continue
                val oldID = obj.optString("id")
                if (oldID.isEmpty()) continue
                buildAlarmPendingIntent(
                    appCtx,
                    oldID,
                    "",
                    "",
                    PendingIntent.FLAG_NO_CREATE or PendingIntent.FLAG_IMMUTABLE,
                )?.let { pi ->
                    am.cancel(pi)
                    pi.cancel()
                }
            }
        }

        val editor = prefs(appCtx).edit().putBoolean(KEY_ENABLED, enabled)
        if (!enabled) {
            editor.putString(KEY_REMINDERS, "[]").apply()
            return
        }
        editor.putString(KEY_REMINDERS, reminders.toString()).apply()

        val fired = loadFiredSet(appCtx)
        val nowMs = System.currentTimeMillis()
        for (i in 0 until reminders.length()) {
            val obj = reminders.optJSONObject(i) ?: continue
            val id = obj.optString("id")
            val triggerAt = obj.optLong("triggerAt", 0L)
            val title = obj.optString("title")
            val body = obj.optString("body")
            if (id.isEmpty() || triggerAt <= nowMs || fired.contains(id)) continue
            scheduleExact(appCtx, id, triggerAt, title, body)
        }
    }

    fun handleFireIntent(context: Context, intent: Intent) {
        if (intent.action != ACTION_FIRE_ALARM) return
        if (!prefs(context).getBoolean(KEY_ENABLED, true)) return
        val id = intent.getStringExtra("id") ?: return
        if (loadFiredSet(context).contains(id)) return
        val title = intent.getStringExtra("title") ?: "今天"
        val body = intent.getStringExtra("body") ?: ""
        showNotification(context, id, title, body)
    }

    fun reschedulePersisted(context: Context) {
        val appCtx = context.applicationContext
        if (!prefs(appCtx).getBoolean(KEY_ENABLED, true)) return
        val raw = prefs(appCtx).getString(KEY_REMINDERS, "[]") ?: "[]"
        val arr = runCatching { JSONArray(raw) }.getOrNull() ?: return
        val fired = loadFiredSet(appCtx)
        val nowMs = System.currentTimeMillis()
        for (i in 0 until arr.length()) {
            val obj = arr.optJSONObject(i) ?: continue
            val id = obj.optString("id")
            val triggerAt = obj.optLong("triggerAt", 0L)
            val title = obj.optString("title")
            val body = obj.optString("body")
            if (id.isEmpty() || fired.contains(id)) continue
            if (triggerAt > nowMs) {
                scheduleExact(appCtx, id, triggerAt, title, body)
            } else if (nowMs - triggerAt <= MAX_LATE_MS) {
                showNotification(appCtx, id, title, body)
            }
        }
    }
}

/** Handles exact alarm broadcasts and restores scheduled alarms after reboot or time change. */
class TodayAlarmReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent?) {
        val act = intent?.action ?: return
        when (act) {
            "dev.mygo.today.FIRE_ALARM" -> TodayAlarmStore.handleFireIntent(context, intent)
            Intent.ACTION_BOOT_COMPLETED,
            Intent.ACTION_MY_PACKAGE_REPLACED,
            Intent.ACTION_TIME_CHANGED,
            Intent.ACTION_TIMEZONE_CHANGED,
            -> TodayAlarmStore.reschedulePersisted(context)
        }
    }
}

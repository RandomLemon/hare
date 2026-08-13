package com.randomlemon.hare

import android.os.Bundle
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.lifecycle.lifecycleScope
import com.randomlemon.hare.device.CpuMonitor
import com.randomlemon.hare.ui.MainScreen
import com.randomlemon.hare.ui.theme.HareTheme
import kotlinx.coroutines.launch

class MainActivity : ComponentActivity() {

    /** 进程级标记：仅探测失败提示一次，避免旋转重建 Activity 重复弹 toast。 */
    private companion object {
        @Volatile private var rootFailureNotified = false
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        setContent {
            HareTheme {
                MainScreen()
            }
        }
        checkRootAccess()
    }

    /** 启动时探测 su 权限；不可用时提示「获取su权限失败」。 */
    private fun checkRootAccess() {
        lifecycleScope.launch {
            if (!CpuMonitor.isRootAvailable() && !rootFailureNotified) {
                rootFailureNotified = true
                Toast.makeText(this@MainActivity, "获取su权限失败", Toast.LENGTH_SHORT).show()
            }
        }
    }
}

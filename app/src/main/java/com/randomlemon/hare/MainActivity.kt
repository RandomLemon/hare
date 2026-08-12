package com.randomlemon.hare

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import com.randomlemon.hare.ui.MainScreen
import com.randomlemon.hare.ui.theme.HareTheme

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        setContent {
            HareTheme {
                MainScreen()
            }
        }
    }
}

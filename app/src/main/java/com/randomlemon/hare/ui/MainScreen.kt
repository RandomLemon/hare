package com.randomlemon.hare.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Favorite
import androidx.compose.material.icons.filled.Home
import androidx.compose.material.icons.filled.Notifications
import androidx.compose.material.icons.filled.Person
import androidx.compose.material3.Icon
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.tooling.preview.Preview
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import com.randomlemon.hare.ui.theme.HareTheme

/** 底部导航的四个页签，当前均为占位内容。 */
enum class MainTab(val label: String, val icon: ImageVector) {
    Home("首页", Icons.Filled.Home),
    Favorites("收藏", Icons.Filled.Favorite),
    Messages("消息", Icons.Filled.Notifications),
    Profile("我的", Icons.Filled.Person),
}

@Composable
fun MainScreen(
    initialTab: MainTab = MainTab.Home,
    monitorViewModel: MonitorViewModel = viewModel(),
) {
    var selectedTab by rememberSaveable { mutableStateOf(initialTab) }
    // 采样历史由 ViewModel 持有：Activity 重建与底部页签切换均不丢失。
    val cpuSamples by monitorViewModel.cpuSamples.collectAsStateWithLifecycle()
    val memorySamples by monitorViewModel.memorySamples.collectAsStateWithLifecycle()
    val gpuSamples by monitorViewModel.gpuSamples.collectAsStateWithLifecycle()

    Scaffold(
        modifier = Modifier.fillMaxSize(),
        bottomBar = { MainBottomBar(selectedTab = selectedTab, onSelect = { selectedTab = it }) }
    ) { innerPadding ->
        when (selectedTab) {
            MainTab.Home -> Column(
                modifier = Modifier
                    .padding(innerPadding)
                    .verticalScroll(rememberScrollState())
                    .padding(16.dp),
                verticalArrangement = Arrangement.spacedBy(16.dp),
            ) {
                DeviceInfoCard()
                CpuDetailCard(samples = cpuSamples)
                MemoryDetailCard(samples = memorySamples)
                GpuDetailCard(samples = gpuSamples)
            }
            else -> PlaceholderScreen(tab = selectedTab, modifier = Modifier.padding(innerPadding))
        }
    }
}

@Composable
private fun MainBottomBar(selectedTab: MainTab, onSelect: (MainTab) -> Unit) {
    NavigationBar {
        MainTab.entries.forEach { tab ->
            NavigationBarItem(
                selected = tab == selectedTab,
                onClick = { onSelect(tab) },
                icon = { Icon(imageVector = tab.icon, contentDescription = tab.label) },
                label = { Text(tab.label) },
            )
        }
    }
}

@Composable
private fun PlaceholderScreen(tab: MainTab, modifier: Modifier = Modifier) {
    Column(
        modifier = modifier.fillMaxSize(),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.Center,
    ) {
        Icon(imageVector = tab.icon, contentDescription = null, modifier = Modifier.size(48.dp))
        Spacer(modifier = Modifier.height(12.dp))
        Text("${tab.label}页面（占位）")
    }
}

@Preview(name = "首页", group = "MainScreen", showBackground = true)
@Composable
fun MainScreenPreviewHome() {
    HareTheme {
        MainScreen(initialTab = MainTab.Home, monitorViewModel = MonitorViewModel())
    }
}

@Preview(name = "收藏", group = "MainScreen", showBackground = true)
@Composable
fun MainScreenPreviewFavorites() {
    HareTheme {
        MainScreen(initialTab = MainTab.Favorites, monitorViewModel = MonitorViewModel())
    }
}

@Preview(name = "消息", group = "MainScreen", showBackground = true)
@Composable
fun MainScreenPreviewMessages() {
    HareTheme {
        MainScreen(initialTab = MainTab.Messages, monitorViewModel = MonitorViewModel())
    }
}

@Preview(name = "我的", group = "MainScreen", showBackground = true)
@Composable
fun MainScreenPreviewProfile() {
    HareTheme {
        MainScreen(initialTab = MainTab.Profile, monitorViewModel = MonitorViewModel())
    }
}

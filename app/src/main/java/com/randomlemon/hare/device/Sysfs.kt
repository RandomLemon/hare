package com.randomlemon.hare.device

import java.io.File

/** 读取 sysfs 节点：先普通读取，SELinux 拒绝时经 [RootExec] 以 root 重读；两者均失败返回 null。 */
internal fun readSysfs(path: String): String? {
    val direct = runCatching { File(path).readText().trim() }.getOrNull()
        ?.takeIf { it.isNotEmpty() }
    if (direct != null) return direct
    if (!RootExec.isAvailable()) return null
    return RootExec.exec("cat $path")?.trim()?.takeIf { it.isNotEmpty() }
}

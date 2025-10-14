import {useEffect, useState} from 'react';

import BannerGD from "./assets/images/BannerGD.png"
import {GDPS, gdps_get, useInterval} from "./lib/api";
import {FontAwesomeIcon} from "@fortawesome/react-fontawesome";
import {faCirclePlay, faPlay, faPlusCircle, faRefresh, faUser} from "@fortawesome/free-solid-svg-icons";
import {ListServers, PatchGDPS, Read, StartGDPS} from "../wailsjs/go/main/App";
import AnsiToHtml from "ansi-to-html"
import clsx from "clsx";
import {Dialog, DialogClose, DialogContent, DialogTitle, DialogTrigger} from "./components/ui/dialog";
import {Input} from "@/components/ui/input";
import {Button} from "@/components/ui/button";
import {Sidebar, SidebarContent, SidebarProvider} from "@/components/ui/sidebar";
import {Card, CardContent} from "@/components/ui/card";

const VERSION = "1.1"

const AnsiConverter = new AnsiToHtml({
    colors: { 34: "#0d6efd" }
})

// Аккуратный парсер ID:
// - принимает либо чистый 4-символьный ID
// - либо ссылку и берёт из неё 4-символьный сегмент пути (например 000S)
function extractSrvid(input: string): string {
    if (!input) return ""
    const raw = input.trim()

    if (/^[A-Za-z0-9]{4}$/.test(raw)) return raw.toUpperCase()

    try {
        const url = new URL(raw)
        const seg = url.pathname.split("/").filter(Boolean).find(s => /^[A-Za-z0-9]{4}$/.test(s))
        return seg ? seg.toUpperCase() : ""
    } catch {
        // не URL — ищем отдельный 4-символьный токен
        const m = raw.match(/(?:^|[\/\s])([A-Za-z0-9]{4})(?=[\/\s]|$)/)
        return m?.[1]?.toUpperCase() ?? ""
    }
}

type ServerInfoMap = Record<string, GDPS | undefined>

const getServers = async (serverList: string[]): Promise<ServerInfoMap> => {
    const res = await Promise.all(serverList.map(id => gdps_get(id)))
    return res.reduce<ServerInfoMap>((acc, item) => {
        if (item?.server?.srvid) {
            acc[item.server.srvid] = item
        }
        return acc
    }, {})
}

function App() {
    const [srv, setSrv] = useState<GDPS>()
    const [serverList, setServerList] = useState<string[]>([])
    const [serversInfo, setServersinfo] = useState<ServerInfoMap>({})
    const [lockedState, setLockedState] = useState<boolean>(false)
    const [srvid, setSrvid] = useState<string>("")
    const [srvidToInstall, setSrvidToInstall] = useState<string>("")
    const [patchDialogOpen, setPatchDialogOpen] = useState<boolean>(false)
    const [patchResult, setPatchResult] = useState<string>("")

    useEffect(() => {
        ListServers()
            .then(v => {
                const list = v || []
                setServerList(list)
                if (list.length) {
                    setSrvid(prev => prev || list[0])
                }
            })
            .catch(err => {
                console.error("Failed to load server list", err)
            })
    }, [])

    useEffect(() => {
        if (!serverList.length) {
            setServersinfo({})
            return
        }

        let cancelled = false

        getServers(serverList)
            .then(map => {
                if (!cancelled) {
                    setServersinfo(prev => {
                        const next: ServerInfoMap = {}
                        serverList.forEach(id => {
                            next[id] = map[id] ?? prev[id]
                        })
                        return next
                    })
                }
            })
            .catch(err => {
                console.error("Failed to load server info", err)
            })

        return () => {
            cancelled = true
        }
    }, [serverList])

    useEffect(() => {
        if (!srvid) {
            setSrv(undefined)
            return
        }
        gdps_get(srvid).then(r => setSrv(r || undefined))
    }, [srvid])

    const handleInstall = async (e?: React.FormEvent) => {
        e?.preventDefault()
        if (lockedState) return

        const id = extractSrvid(srvidToInstall)
        if (!id) {
            alert("Введите корректный 4-символьный ID или ссылку, содержащую ID")
            return
        }

        try {
            setLockedState(true)

            const data = await gdps_get(id)
            if (!data) {
                alert("Сервер не найден")
                return
            }

            // Добавим в список, если ещё нет
            setServerList(prev => prev.includes(id) ? prev : [id, ...prev])
            setServersinfo(prev => ({
                ...prev,
                [id]: data
            }))

            // Выбираем установленный сервер
            setSrv(data)
            setSrvid(id)

            const v = await PatchGDPS(`https://gdps.rigby.host/${id}/db////`)
            setPatchResult(v)
            alert("GDPS патчинг завершен!\n" + v)

            try {
                const refreshed = await ListServers()
                if (refreshed?.length) {
                    setServerList(refreshed)
                }
            } catch (refreshErr) {
                console.error("Failed to refresh server list", refreshErr)
            }

            setPatchDialogOpen(false)
            setSrvidToInstall("")
        } catch (err: any) {
            setPatchResult("Error: " + err.toString())
            alert("Ошибка при патчинге!\n" + err.toString())
        } finally {
            setLockedState(false)
        }
    }

    return (
        <SidebarProvider>
            <Dialog open={patchDialogOpen} onOpenChange={setPatchDialogOpen}>
                <div className="z-[9999] fixed left-0 top-0 w-full h-8 draggable"></div>
                <div className="flex h-screen">
                    <Sidebar>
                        <SidebarContent>
                            <p className="mx-auto text-gray-300 text-sm mt-[10vh] font-bold">Установленные серверы</p>
                            <div className="flex flex-col gap-4 overflow-y-scroll no-scrollbar">
                                {serverList.length === 0 && (
                                    <p className="text-center text-sm text-slate-300 py-6">Нет установленных серверов</p>
                                )}
                                {serverList.map(id => {
                                    const info = serversInfo[id]
                                    const isActive = srvid === id
                                    const iconUrl = info?.server.icon?.trim()
                                    const title = info?.server.srvName?.trim() || `GDPS ${id}`
                                    const stats = info
                                        ? `${info.server.userCount ?? 0} игроков • ${info.server.levelCount ?? 0} уровней`
                                        : "Загрузка информации..."

                                    return (
                                        <Card
                                            key={id}
                                            className={clsx(
                                                "mx-3 cursor-pointer border border-white/10 bg-white/5 transition-colors duration-150",
                                                "hover:bg-white/10 hover:border-white/20",
                                                isActive && "border-white/50 bg-white/20 shadow-lg"
                                            )}
                                            onClick={() => setSrvid(id)}
                                        >
                                            <CardContent className="flex items-center gap-3 p-3">
                                                {iconUrl ? (
                                                    <img
                                                        src={iconUrl}
                                                        alt={title}
                                                        loading="lazy"
                                                        className="h-16 w-16 rounded-xl object-cover shadow-sm"
                                                    />
                                                ) : (
                                                    <div className="flex h-16 w-16 items-center justify-center rounded-xl bg-white/10 text-lg font-semibold text-white/80 shadow-inner">
                                                        {id.slice(0, 2).toUpperCase()}
                                                    </div>
                                                )}
                                                <div className="min-w-0 flex-1">
                                                    <p className="truncate text-sm font-medium text-white/90">{title}</p>
                                                    <p className="truncate text-xs text-slate-300">{id}</p>
                                                    <p className="mt-1 text-xs text-slate-400">{stats}</p>
                                                </div>
                                            </CardContent>
                                        </Card>
                                    )
                                })}
                                <DialogTrigger asChild>
                                    <Button onClick={() => setSrvidToInstall("")} className="mx-3">
                                        <FontAwesomeIcon icon={faPlusCircle}/> Добавить
                                    </Button>
                                </DialogTrigger>
                            </div>
                        </SidebarContent>

                        <span className="mt-auto text-xs opacity-50">
              RigbyLauncher v{VERSION}
            </span>
                    </Sidebar>

                    <div className="h-full flex-1 flex flex-col">
                        <div className="relative">
                            <img src={BannerGD}/>
                            <div className="absolute top-0 left-0 w-full h-full bg-gradient-to-b from-transparent to-background"></div>
                        </div>

                        <div className="flex flex-col relative z-50 mx-8 -mt-28 bg-opacity-75 rounded-xl">
                            <Card>
                                <CardContent className="flex gap-4">
                                    <img src={srv?.server.icon} className="aspect-square w-24 rounded-lg"/>
                                    <div className="">
                                        <p className="text-2xl text-nowrap text-ellipsis">
                                            {srv?.server.srvName || "Выберите сервер"}
                                        </p>
                                        <p className="text-slate-200 text-sm flex items-center gap-2">
                      <span>
                        <FontAwesomeIcon icon={faUser}/> {srv?.server.userCount || 0}
                      </span>
                                            •
                                            <span>
                        <FontAwesomeIcon icon={faCirclePlay}/> {srv?.server.levelCount || 0}
                      </span>
                                        </p>
                                    </div>
                                </CardContent>
                            </Card>

                            <div className="flex flex-col-reverse p-4 max-h-28 overflow-x-hidden overflow-y-auto no-scrollbar w-full">
                                <Log/>
                            </div>
                        </div>

                        <div className="flex gap-2 mx-auto mt-auto p-4">
                            <Button
                                onClick={() => srv && StartGDPS(srv.server.srvid, srv.server.srvName)}
                                disabled={lockedState || !srv}
                                className="w-fit"
                            >
                                <FontAwesomeIcon icon={faPlay}/> Запустить
                            </Button>
                            <Button
                                disabled={lockedState || !srv}
                                onClick={async () => {
                                    if (!srv || lockedState) return
                                    setLockedState(true)
                                    try {
                                        const v = await PatchGDPS(`https://gdps.rigby.host/${srv.server.srvid}/database/`)
                                        setPatchResult(v)
                                        alert("GDPS патчинг завершен!\n" + v)

                                        try {
                                            const refreshed = await ListServers()
                                            if (refreshed?.length) {
                                                setServerList(refreshed)
                                            }
                                        } catch (refreshErr) {
                                            console.error("Failed to refresh server list", refreshErr)
                                        }
                                    } catch (err: any) {
                                        setPatchResult("Error: " + err.toString())
                                        alert("Ошибка при патчинге!\n" + err.toString())
                                    } finally {
                                        setLockedState(false)
                                    }
                                }}
                            >
                                <FontAwesomeIcon icon={faRefresh}/>
                            </Button>
                        </div>
                    </div>
                </div>

                <DialogContent
                    className="z-[99] fixed left-1/2 top-1/2 max-h-[85vh] w-[90vw] max-w-[500px] -translate-x-1/2 -translate-y-1/2  p-4 shadow-[var(--shadow-6)] focus:outline-none data-[state=open]:animate-contentShow
            bg-sidebar rounded-xl border-1 border-white border-opacity-25"
                >
                    <DialogTitle className="m-0 text-[17px] font-medium text-mauve12">
                        Добавить GDPS
                    </DialogTitle>

                    <form onSubmit={handleInstall} className="flex flex-col gap-4">
                        <div className="flex justify-center">
                            <Input
                                placeholder="ID (например 000S) или ссылка на GDPS"
                                value={srvidToInstall}
                                autoComplete="off"
                                onChange={e => setSrvidToInstall(e.target.value)}
                                className="px-3 py-1.5 rounded-lg outline-none text-sm bg-background"
                            />
                        </div>

                        <div className="mt-[10px] flex gap-2 items-center justify-end">
                            <DialogClose asChild>
                                <Button variant="destructive" type="button">
                                    Отмена
                                </Button>
                            </DialogClose>
                            <Button type="submit" disabled={lockedState}>
                                Установить
                            </Button>
                        </div>
                    </form>
                </DialogContent>
            </Dialog>
        </SidebarProvider>
    )
}

export default App

const Log = () => {
    const [log, setlog] = useState<string>("")

    useInterval(() => {
        Read().then(v => setlog((l) => `${l}${v}`))
    }, 200)

    return (
        <p
            className="whitespace-pre font-mono text-xs text-slate-200"
            dangerouslySetInnerHTML={{
                __html: log ? AnsiConverter.toHtml(log.replaceAll("\n\n", "\n")) : "Здесь будет вывод консоли во время установки"
            }}
        />
    )
}

import axios from "axios";
import { env } from "process";
import {useEffect, useRef} from "react";

const API_URL = import.meta.env.VITE_API_URL as string | undefined;
const api = axios.create({
  baseURL: API_URL
});

export const gdps_top = async (page = 0) => {
    const {data} = await api.get(`fetch/gd/top?offset=${page}`)
    return data
}
export const gdps_get = async (srvid: string): Promise<GDPS | null> => {
    const {data} = await api.get<GDPS>(`gdps/${srvid}/fetch`)
    return data.server.srvid ? data: null
}

export const gdps_repatch = async (srvid: string): Promise<Repatch> => {
    const {data} = await api.get<Repatch>(`repatch/gd/${srvid}`)
    return data
}

export type Repatch = {
    name: string,
    srvid: string,
    players: number,
    levels: number,
    icon: string,
    version: "2.2" | "2.1" | "2.0" | "1.9"
    recipe: string
}


export type GDPS = {
    success: boolean,
    server: {
        srvid: string,
        srvName: string,
        description: string,
        icon: string,
        userCount: number,
        levelCount: number,
        textAlign: string
    }
}


export const useInterval = (callback: ()=>void, delay: number) => {

    const savedCallback = useRef<typeof callback>(callback)

    useEffect(() => {
        savedCallback.current = callback
    }, [callback])


    useEffect(() => {
        function tick() {
            savedCallback.current?.()
        }
        if (delay !== null) {
            const id = setInterval(tick, delay)
            return () => clearInterval(id)
        }
    }, [delay])
}

import {
  Area, AreaChart, CartesianGrid, ResponsiveContainer, Tooltip, XAxis, YAxis,
} from "recharts";

export type TrafficPoint = { time: string; requests: number; rateLimited: number };

export default function TrafficChart({ height, data = [] }: { height: number; data?: TrafficPoint[] }) {
  return (
    <ResponsiveContainer width="100%" height={height}>
      <AreaChart data={data} margin={{ top: 12, right: 8, left: -18, bottom: 0 }}>
        <defs>
          <linearGradient id="trafficFill" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor="#5b9c7d" stopOpacity={0.19} />
            <stop offset="100%" stopColor="#5b9c7d" stopOpacity={0} />
          </linearGradient>
        </defs>
        <CartesianGrid stroke="#edf0eb" strokeDasharray="3 5" vertical={false} />
        <XAxis dataKey="time" tickLine={false} axisLine={false} tick={{ fill: "#98a19b", fontSize: 11 }} />
        <YAxis tickLine={false} axisLine={false} tick={{ fill: "#98a19b", fontSize: 11 }} />
        <Tooltip />
        <Area type="monotone" dataKey="requests" stroke="#477e63" strokeWidth={2} fill="url(#trafficFill)" />
        <Area type="monotone" dataKey="rateLimited" stroke="#c49a5e" strokeWidth={2} fill="none" />
      </AreaChart>
    </ResponsiveContainer>
  );
}

import { create } from "zustand";

interface AuthState {
    isUnlocked: boolean;
    hasUser: boolean;
    hasPassword: boolean;
    setUnlocked: (val: boolean) => void;
    setHasUser: (val: boolean) => void;
    setHasPassword: (val: boolean) => void;
}

export const useAuthStore = create<AuthState>((set) => ({
    isUnlocked: false,
    hasUser: false,
    hasPassword: false,
    setUnlocked: (val) => set({isUnlocked: val}),
    setHasUser: (val) => set({hasUser: val}),
    setHasPassword: (val) => set({hasPassword: val}),
}));
import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { HostService } from "../../bindings/elka-desktop/backend/internal/services/blob";
import { Host } from "../../bindings/elka-desktop/backend/internal/services/blob/";
import { GROUPS_QUERY_KEY } from "@/hooks/useGroups";
import { handleAppError } from "@/lib/error";

export const HOSTS_QUERY_KEY = ["hosts"];

export function useHosts() {
    return useQuery({
        queryKey: HOSTS_QUERY_KEY,
        queryFn: async () => HostService.GetAll(),
    });
}

export function useSaveHost() {
    const queryClient = useQueryClient();

    return useMutation({
        mutationFn: async (host: Host) => HostService.Save(host),
        onSuccess: () => queryClient.invalidateQueries({queryKey: HOSTS_QUERY_KEY}),
        onError: (error) => {
            handleAppError(error);
        },
    });
}

export function useDeleteHost() {
    const queryClient = useQueryClient();

    return useMutation({
        mutationFn: async (id: string) => HostService.Delete(id),
        onSuccess: async () => {
            // A deleted host can be a group's shared jump host, and the backend unlinks it from
            // the group as well, so both lists have to be reread.
            await queryClient.invalidateQueries({queryKey: HOSTS_QUERY_KEY});
            await queryClient.invalidateQueries({queryKey: GROUPS_QUERY_KEY});
        },
        onError: (error) => {
            handleAppError(error);
        },
    });
}
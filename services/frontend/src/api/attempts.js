import { pb } from '@/lib/pb'

export const fetchLastAttempt = (labId) =>
  pb.collection('attempts').getFirstListItem(`lab = "${labId}"`, { sort: '-updated', requestKey: `last-attempt-${labId}` })

export const fetchAttempt = (attemptId) =>
  pb.collection('attempts').getOne(attemptId, { requestKey: null })

export const createAttempt = (labId, labName) =>
  pb.collection('attempts').create({ lab: labId, lab_name: labName, user: pb.authStore.record.id })

export const fetchActiveAttempt = () =>
  pb.collection('attempts')
    .getFirstListItem('current_state != "decommissioned"', { requestKey: 'active-attempt' })
    .catch(e => e?.status === 404 ? null : Promise.reject(e))

export const decommissionAttempt = (attemptId) =>
  pb.collection('attempts').update(attemptId, { desired_state: 'decommissioned' })

export const finishAttempt = (attemptId) =>
  pb.collection('attempts').update(attemptId, { desired_state: 'finished' })

export const subscribeToAttempt = (attemptId, callback) =>
  pb.collection('attempts').subscribe(attemptId, callback)
